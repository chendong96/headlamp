/*
Copyright 2026 The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package devops

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

const (
	kanikoBuildTimeout      = 20 * time.Minute
	kanikoConfigMapMaxBytes = 700 * 1024 // 700 KiB safe margin under Kubernetes 1 MiB ConfigMap limit
)

type kanikoBuildResult struct {
	TargetImage string
	JobName     string
}

// BuildAndPushKaniko packages the Dockerfile and uploaded artifact into a build
// context, launches a Kubernetes Kaniko Job in the selected build cluster and
// namespace, streams Pod logs into logf, and cleans up temporary auth secrets.
//
// Large contexts (> 700 KiB) are delivered automatically via a Kubernetes API
// Server pods/exec stream into a wait-context initContainer (no inbound cluster
// connectivity required), or via HTTP if ContextServerURL is explicitly set.
func BuildAndPushKaniko(
	ctx context.Context,
	svc *Service,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	sourceReg *RegistryConfig,
	targetReg RegistryConfig,
	req TaskRequest,
	taskID string,
	artifactPath string,
	artifactName string,
	logf func(format string, args ...any),
) (*kanikoBuildResult, error) {
	ctx, cancel := context.WithTimeout(ctx, kanikoBuildTimeout)
	defer cancel()

	targetHost, err := targetReg.Host()
	if err != nil {
		return nil, fmt.Errorf("invalid target registry: %w", err)
	}
	targetRepo := strings.Trim(strings.TrimSpace(req.TargetRepository), "/")
	targetTag := strings.TrimSpace(req.TargetTag)
	fullTargetImage := fmt.Sprintf("%s/%s:%s", targetHost, targetRepo, targetTag)

	cfgView := svc.ConfigView()
	kanikoImage := NormalizeImageRef(req.Build.KanikoImage)
	if kanikoImage == "" {
		kanikoImage = cfgView.DefaultKanikoImage
	}
	if kanikoImage == "" {
		return nil, errors.New("未配置内网 Kaniko Executor 镜像，请先在「仓库与基础镜像 → Kaniko 构建默认设置」中配置，或在构建表单中填写")
	}
	helperImage := pickHelperImage(req, cfgView)
	buildNS := strings.TrimSpace(req.Build.BuildNamespace)
	if buildNS == "" {
		buildNS = cfgView.DefaultBuildNamespace
	}
	buildSA := strings.TrimSpace(req.Build.BuildServiceAccount)
	if buildSA == "" {
		buildSA = cfgView.DefaultBuildServiceAccount
	}

	// Build context archive (Dockerfile + artifact files).
	dockerfile := GenerateDockerfile(req, filepath.Base(artifactName))
	logf("Kaniko 引擎启动：构建集群=%s，命名空间=%s，Kaniko镜像=%s", req.Build.BuildCluster, buildNS, kanikoImage)
	logf("生成的 Dockerfile：\n%s", strings.TrimSpace(dockerfile))

	contextArchivePath, contextSize, err := buildKanikoContextArchive(req, dockerfile, artifactPath, filepath.Base(artifactName))
	if err != nil {
		return nil, fmt.Errorf("preparing Kaniko build context: %w", err)
	}
	defer os.Remove(contextArchivePath)

	// Create temporary dockerconfigjson Secret used both for Kubelet imagePullSecrets
	// (pulling private Kaniko / helper images) and Kaniko's /kaniko/.docker/config.json.
	safeSuffix := strings.TrimPrefix(taskID, "task-")
	authSecretName := fmt.Sprintf("headlamp-kaniko-auth-%s", safeSuffix)
	dockerCfgJSON, err := buildDockerConfigJSON(sourceReg, targetReg)
	if err != nil {
		return nil, fmt.Errorf("building docker config json: %w", err)
	}

	authSecret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      authSecretName,
			Namespace: buildNS,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "headlamp-devops",
				"headlamp.dev/devops-task":     taskID,
			},
		},
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{
			corev1.DockerConfigJsonKey: dockerCfgJSON,
		},
	}

	if _, err := clientset.CoreV1().Secrets(buildNS).Create(ctx, authSecret, metav1.CreateOptions{}); err != nil {
		return nil, fmt.Errorf("creating kaniko registry auth secret: %w", err)
	}
	defer func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cleanupCancel()
		_ = clientset.CoreV1().Secrets(buildNS).Delete(cleanupCtx, authSecretName, metav1.DeleteOptions{})
	}()

	// Choose build context delivery mechanism:
	// 1. <= 700 KiB: direct ConfigMap volume (no initContainer needed).
	// 2. > 700 KiB & ContextServerURL configured: initContainer wget from Headlamp.
	// 3. > 700 KiB & no ContextServerURL: stream context.tar.gz through K8s API pods/exec.
	var (
		initContainers []corev1.Container
		extraVolumes   []corev1.Volume
		contextToken   string
		contextCMName  string
		useExecStream  bool
	)

	if contextSize <= kanikoConfigMapMaxBytes {
		cmData, err := os.ReadFile(contextArchivePath)
		if err != nil {
			return nil, fmt.Errorf("reading context archive: %w", err)
		}
		contextCMName = fmt.Sprintf("headlamp-kaniko-ctx-%s", safeSuffix)
		cm := &corev1.ConfigMap{
			ObjectMeta: metav1.ObjectMeta{
				Name:      contextCMName,
				Namespace: buildNS,
				Labels: map[string]string{
					"app.kubernetes.io/managed-by": "headlamp-devops",
					"headlamp.dev/devops-task":     taskID,
				},
			},
			BinaryData: map[string][]byte{
				"context.tar.gz": cmData,
			},
		}
		if _, err := clientset.CoreV1().ConfigMaps(buildNS).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
			return nil, fmt.Errorf("creating kaniko context configmap: %w", err)
		}
		defer func() {
			cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cleanupCancel()
			_ = clientset.CoreV1().ConfigMaps(buildNS).Delete(cleanupCtx, contextCMName, metav1.DeleteOptions{})
		}()

		extraVolumes = append(extraVolumes, corev1.Volume{
			Name: "build-context",
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{Name: contextCMName},
				},
			},
		})
		logf("构建上下文 %.1f KiB，已通过临时 ConfigMap (%s) 注入 Kaniko Pod", float64(contextSize)/1024, contextCMName)
	} else if contextServerURL := resolveContextServerURL(req, cfgView); contextServerURL != "" {
		token, err := svc.RegisterContext(contextArchivePath, kanikoBuildTimeout)
		if err != nil {
			return nil, fmt.Errorf("registering kaniko context token: %w", err)
		}
		contextToken = token
		defer svc.RevokeContext(contextToken)

		if helperImage == "" {
			return nil, errors.New("大包构建上下文超过 700 KiB，请配置基础镜像或内网大包辅助镜像（如 Harbor 中的 busybox）")
		}
		contextURL := fmt.Sprintf("%s/devops/contexts/%s", contextServerURL, contextToken)
		initContainers = append(initContainers, corev1.Container{
			Name:    "fetch-context",
			Image:   helperImage,
			Command: []string{"sh", "-c"},
			Args: []string{
				fmt.Sprintf("set -e; wget -qO /workspace/context.tar.gz %q && tar -xzf /workspace/context.tar.gz -C /workspace && rm -f /workspace/context.tar.gz", contextURL),
			},
			VolumeMounts: []corev1.VolumeMount{
				{Name: "workspace", MountPath: "/workspace"},
			},
		})
		logf("构建上下文 %.2f MiB，将由 initContainer（%s）从 Headlamp 临时上下文接口拉取", float64(contextSize)/(1024*1024), helperImage)
	} else {
		if restConfig == nil {
			return nil, errors.New("无法获取集群 REST 配置，不能通过 K8s API 流式上传大构建上下文")
		}
		if helperImage == "" {
			return nil, errors.New("大包构建上下文超过 700 KiB，请配置基础镜像或内网大包辅助镜像（如 Harbor 中的 busybox）")
		}
		useExecStream = true
		initContainers = append(initContainers, corev1.Container{
			Name:    "wait-context",
			Image:   helperImage,
			Command: []string{"sh", "-c"},
			Args: []string{
				"trap 'exit 0' TERM; while [ ! -f /workspace/.ready ]; do sleep 1; done",
			},
			VolumeMounts: []corev1.VolumeMount{
				{Name: "workspace", MountPath: "/workspace"},
			},
		})
		logf("构建上下文 %.2f MiB，将通过 K8s API 流式上传到 initContainer（%s）", float64(contextSize)/(1024*1024), helperImage)
	}

	kanikoArgs := []string{
		"--destination=" + fullTargetImage,
		"--dockerfile=Dockerfile",
	}
	if contextCMName != "" {
		kanikoArgs = append(kanikoArgs, "--context=tar:///context/context.tar.gz")
	} else {
		kanikoArgs = append(kanikoArgs, "--context=dir:///workspace")
	}

	if targetReg.Scheme() == "http" {
		kanikoArgs = append(kanikoArgs, "--insecure")
	}
	if targetReg.InsecureSkipTLS {
		kanikoArgs = append(kanikoArgs, "--skip-tls-verify")
	}
	if sourceReg != nil {
		if sourceReg.Scheme() == "http" {
			kanikoArgs = append(kanikoArgs, "--insecure-pull")
		}
		if sourceReg.InsecureSkipTLS {
			kanikoArgs = append(kanikoArgs, "--skip-tls-verify-pull")
		}
	}

	volumeMounts := []corev1.VolumeMount{
		{Name: "kaniko-auth", MountPath: "/kaniko/.docker", ReadOnly: true},
	}
	volumes := []corev1.Volume{
		{
			Name: "kaniko-auth",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: authSecretName,
					Items: []corev1.KeyToPath{
						{Key: corev1.DockerConfigJsonKey, Path: "config.json"},
					},
				},
			},
		},
	}
	if contextCMName != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "build-context",
			MountPath: "/context",
			ReadOnly:  true,
		})
	} else {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "workspace",
			MountPath: "/workspace",
		})
		volumes = append(volumes, corev1.Volume{
			Name:         "workspace",
			VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}},
		})
	}
	volumes = append(volumes, extraVolumes...)

	jobName := fmt.Sprintf("headlamp-build-%s", safeSuffix)
	backoffLimit := int32(0)
	ttlSeconds := int32(600)

	job := &batchv1.Job{
		ObjectMeta: metav1.ObjectMeta{
			Name:      jobName,
			Namespace: buildNS,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "headlamp-devops",
				"headlamp.dev/devops-task":     taskID,
			},
		},
		Spec: batchv1.JobSpec{
			BackoffLimit:            &backoffLimit,
			TTLSecondsAfterFinished: &ttlSeconds,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: map[string]string{
						"app.kubernetes.io/managed-by": "headlamp-devops",
						"headlamp.dev/devops-task":     taskID,
					},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName: buildSA,
					ImagePullSecrets:   []corev1.LocalObjectReference{{Name: authSecretName}},
					RestartPolicy:      corev1.RestartPolicyNever,
					InitContainers:     initContainers,
					Containers: []corev1.Container{
						{
							Name:         "kaniko",
							Image:        kanikoImage,
							Args:         kanikoArgs,
							VolumeMounts: volumeMounts,
						},
					},
					Volumes: volumes,
				},
			},
		},
	}

	logf("正在创建 Kaniko Job：%s/%s ...", buildNS, jobName)
	if _, err := clientset.BatchV1().Jobs(buildNS).Create(ctx, job, metav1.CreateOptions{}); err != nil {
		return nil, fmt.Errorf("creating kaniko job: %w", err)
	}

	svc.UpdateTask(taskID, func(t *TaskRecord) {
		t.KanikoJobName = jobName
	})

	if useExecStream {
		if err := uploadContextToInitContainer(ctx, clientset, restConfig, buildNS, jobName, contextArchivePath, contextSize, logf); err != nil {
			return nil, err
		}
	}

	if err := waitForKanikoJob(ctx, clientset, buildNS, jobName, logf); err != nil {
		return nil, err
	}

	logf("Kaniko Job 构建并推送成功：%s", fullTargetImage)
	return &kanikoBuildResult{
		TargetImage: fullTargetImage,
		JobName:     jobName,
	}, nil
}

func resolveContextServerURL(req TaskRequest, cfgView DevOpsConfigView) string {
	if u := strings.TrimRight(strings.TrimSpace(req.Build.ContextServerURL), "/"); u != "" {
		return u
	}
	return strings.TrimRight(strings.TrimSpace(cfgView.ContextServerURL), "/")
}

// pickHelperImage selects an intranet-reachable image with sh + tar for the
// context-delivery initContainer. When left empty, it automatically reuses the
// task's BaseImage so air-gapped clusters never pull public Docker Hub images.
func pickHelperImage(req TaskRequest, cfgView DevOpsConfigView) string {
	if explicit := NormalizeImageRef(req.Build.HelperImage); explicit != "" {
		return explicit
	}
	if cfgView.DefaultHelperImage != "" {
		return cfgView.DefaultHelperImage
	}
	return NormalizeImageRef(req.BaseImage)
}

func uploadContextToInitContainer(
	ctx context.Context,
	clientset kubernetes.Interface,
	restConfig *rest.Config,
	namespace, jobName, archivePath string,
	archiveSize int64,
	logf func(string, ...any),
) error {
	logf("正在等待构建 Pod 的 wait-context 容器就绪...")
	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	var podName string
	lastWarn := ""
	for podName == "" {
		select {
		case <-ctx.Done():
			return fmt.Errorf("等待 wait-context 容器超时: %w", ctx.Err())
		case <-ticker.C:
			pods, err := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
				LabelSelector: "job-name=" + jobName,
			})
			if err != nil || len(pods.Items) == 0 {
				continue
			}
			pod := pods.Items[0]
			for _, st := range pod.Status.InitContainerStatuses {
				if st.Name != "wait-context" {
					continue
				}
				if st.State.Running != nil {
					podName = pod.Name
					break
				}
				if st.State.Waiting != nil && (st.State.Waiting.Reason == "ImagePullBackOff" || st.State.Waiting.Reason == "ErrImagePull") {
					msg := fmt.Sprintf("wait-context 拉取镜像失败（%s）：%s", st.State.Waiting.Reason, st.State.Waiting.Message)
					if msg != lastWarn {
						logf("%s", msg)
						lastWarn = msg
					}
				}
				if st.State.Terminated != nil {
					return fmt.Errorf("wait-context 容器异常退出（code=%d）：%s", st.State.Terminated.ExitCode, st.State.Terminated.Message)
				}
			}
		}
	}

	logf("Pod %s 已就绪，正在流式上传 %.2f MiB 构建上下文...", podName, float64(archiveSize)/(1024*1024))

	f, err := os.Open(archivePath) //nolint:gosec // managed temp archive
	if err != nil {
		return fmt.Errorf("opening context archive: %w", err)
	}
	defer f.Close()

	execReq := clientset.CoreV1().RESTClient().Post().
		Resource("pods").
		Name(podName).
		Namespace(namespace).
		SubResource("exec").
		VersionedParams(&corev1.PodExecOptions{
			Container: "wait-context",
			Command:   []string{"sh", "-c", "tar -xzf - -C /workspace && touch /workspace/.ready"},
			Stdin:     true,
			Stdout:    true,
			Stderr:    true,
		}, scheme.ParameterCodec)

	executor, err := remotecommand.NewSPDYExecutor(restConfig, http.MethodPost, execReq.URL())
	if err != nil {
		return fmt.Errorf("创建 K8s exec 流失败: %w", err)
	}

	var stdout, stderr bytes.Buffer
	if err := executor.StreamWithContext(ctx, remotecommand.StreamOptions{
		Stdin:  f,
		Stdout: &stdout,
		Stderr: &stderr,
	}); err != nil {
		errDetail := strings.TrimSpace(stderr.String())
		if errDetail != "" {
			return fmt.Errorf("流式上传构建上下文失败: %w（容器输出：%s）", err, errDetail)
		}
		return fmt.Errorf("流式上传构建上下文失败: %w", err)
	}

	logf("构建上下文上传并解压完成，Kaniko 容器即将开始构建...")
	return nil
}

func waitForKanikoJob(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace, jobName string,
	logf func(string, ...any),
) error {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()

	loggedPod := false
	lastWarn := ""
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("kaniko job %s/%s timed out or cancelled: %w", namespace, jobName, ctx.Err())
		case <-ticker.C:
			job, err := clientset.BatchV1().Jobs(namespace).Get(ctx, jobName, metav1.GetOptions{})
			if err != nil {
				return fmt.Errorf("polling kaniko job status: %w", err)
			}

			if !loggedPod {
				pods, listErr := clientset.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{
					LabelSelector: "job-name=" + jobName,
				})
				if listErr == nil && len(pods.Items) > 0 {
					pod := pods.Items[0]
					for _, st := range pod.Status.ContainerStatuses {
						if st.Name != "kaniko" {
							continue
						}
						if st.State.Waiting != nil && (st.State.Waiting.Reason == "ImagePullBackOff" || st.State.Waiting.Reason == "ErrImagePull") {
							msg := fmt.Sprintf("kaniko 容器拉取镜像失败（%s）：%s", st.State.Waiting.Reason, st.State.Waiting.Message)
							if msg != lastWarn {
								logf("%s", msg)
								lastWarn = msg
							}
						}
						if st.State.Running != nil || st.State.Terminated != nil {
							loggedPod = true
							logf("Kaniko 容器开始执行：%s（Pod状态：%s）", pod.Name, pod.Status.Phase)
							streamPodLogs(ctx, clientset, namespace, pod.Name, "kaniko", logf)
						}
					}
				}
			}

			if job.Status.Succeeded > 0 {
				return nil
			}
			if job.Status.Failed > 0 {
				return fmt.Errorf("kaniko job %s/%s failed (check pod logs above)", namespace, jobName)
			}
		}
	}
}

func streamPodLogs(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace, podName, containerName string,
	logf func(string, ...any),
) {
	req := clientset.CoreV1().Pods(namespace).GetLogs(podName, &corev1.PodLogOptions{
		Container: containerName,
		Follow:    true,
	})
	rc, err := req.Stream(ctx)
	if err != nil {
		return
	}
	defer rc.Close()

	scanner := bufio.NewScanner(rc)
	scanner.Buffer(make([]byte, 0, 64*1024), 512*1024)
	for scanner.Scan() {
		logf("[kaniko] %s", scanner.Text())
	}
}

func buildKanikoContextArchive(req TaskRequest, dockerfile, artifactPath, artifactFileName string) (string, int64, error) {
	tmpFile, err := os.CreateTemp("", "headlamp-kaniko-ctx-*.tar.gz")
	if err != nil {
		return "", 0, err
	}
	tmpPath := tmpFile.Name()

	cleanup := func(err error) (string, int64, error) {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return "", 0, err
	}

	gz := gzip.NewWriter(tmpFile)
	tw := tar.NewWriter(gz)
	now := time.Now().UTC()

	if err := addTarBytes(tw, "Dockerfile", []byte(dockerfile), 0o644, now); err != nil {
		return cleanup(err)
	}

	switch req.ArtifactType {
	case ArtifactJAR:
		if artifactPath == "" {
			return cleanup(errors.New("jar artifact file is required"))
		}
		if artifactFileName == "" {
			artifactFileName = "app.jar"
		}
		if err := addFileToTar(tw, artifactPath, artifactFileName, 0o644, now); err != nil {
			return cleanup(err)
		}

	case ArtifactFrontend:
		if artifactPath == "" {
			return cleanup(errors.New("frontend archive file is required"))
		}
		if _, err := repackFrontendArchive(tw, artifactPath, "dist", now); err != nil {
			return cleanup(err)
		}
		if req.Build.SPAFallback || strings.TrimSpace(req.Build.CustomNginxConf) != "" {
			nginxConf := req.Build.CustomNginxConf
			if strings.TrimSpace(nginxConf) == "" {
				nginxConf = DefaultNginxConfig(req.Build.AppPort, req.Build.NginxRoot, req.Build.SPAFallback)
			}
			if err := addTarBytes(tw, "default.conf", []byte(nginxConf), 0o644, now); err != nil {
				return cleanup(err)
			}
		}

	case ArtifactCustom:
		if artifactPath != "" {
			if artifactFileName == "" {
				artifactFileName = "artifact"
			}
			if err := addFileToTar(tw, artifactPath, artifactFileName, 0o644, now); err != nil {
				return cleanup(err)
			}
		}
	}

	if err := tw.Close(); err != nil {
		return cleanup(err)
	}
	if err := gz.Close(); err != nil {
		return cleanup(err)
	}
	info, err := tmpFile.Stat()
	if err != nil {
		return cleanup(err)
	}
	if err := tmpFile.Close(); err != nil {
		return cleanup(err)
	}

	return tmpPath, info.Size(), nil
}

type dockerConfigJSON struct {
	Auths map[string]dockerAuthEntry `json:"auths"`
}

type dockerAuthEntry struct {
	Username string `json:"username,omitempty"`
	Password string `json:"password,omitempty"`
	Auth     string `json:"auth,omitempty"`
}

func buildDockerConfigJSON(sourceReg *RegistryConfig, targetReg RegistryConfig) ([]byte, error) {
	cfg := dockerConfigJSON{
		Auths: map[string]dockerAuthEntry{},
	}

	addReg := func(r RegistryConfig) error {
		host, err := r.Host()
		if err != nil {
			return err
		}
		if r.Username == "" && r.Password == "" {
			return nil
		}
		cfg.Auths[host] = dockerAuthEntry{
			Username: r.Username,
			Password: r.Password,
			Auth:     base64.StdEncoding.EncodeToString([]byte(r.Username + ":" + r.Password)),
		}
		return nil
	}

	if sourceReg != nil {
		if err := addReg(*sourceReg); err != nil {
			return nil, err
		}
	}
	if err := addReg(targetReg); err != nil {
		return nil, err
	}

	return json.Marshal(&cfg)
}
