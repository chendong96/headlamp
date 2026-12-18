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

package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/gorilla/mux"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/auth"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/devops"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/kubeconfig"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/logger"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
)

func (c *HeadlampConfig) initDevOpsService() *devops.Service {
	if c.devopsService != nil {
		return c.devopsService
	}

	dataDir := strings.TrimSpace(c.DevOpsDataDir)
	if dataDir == "" && !c.UseInCluster {
		if configDir, err := os.UserConfigDir(); err == nil && configDir != "" {
			dataDir = filepath.Join(configDir, "Headlamp", "devops")
		}
	}
	if dataDir == "" {
		dataDir = filepath.Join(os.TempDir(), "headlamp-devops")
	}

	svc, err := devops.NewServiceWithOptions(devops.ServiceOptions{
		PresetFile:         c.DevOpsConfigPath,
		DataDir:            dataDir,
		ContextServerURL:   c.DevOpsContextURL,
		DefaultKanikoImage: c.DevOpsKanikoImage,
		DefaultHelperImage: c.DevOpsHelperImage,
	})
	if err != nil {
		logger.Log(logger.LevelError, nil, err, "initializing devops service; falling back to empty defaults")
		svc, _ = devops.NewServiceWithOptions(devops.ServiceOptions{
			DataDir:            dataDir,
			ContextServerURL:   c.DevOpsContextURL,
			DefaultKanikoImage: c.DevOpsKanikoImage,
			DefaultHelperImage: c.DevOpsHelperImage,
		})
	}

	c.devopsService = svc
	return svc
}

func (c *HeadlampConfig) addDevOpsRoutes(r *mux.Router) {
	svc := c.initDevOpsService()
	protect := auth.NewBackendTokenMiddleware(c.UseInCluster)

	// One-time token-authenticated context download endpoint used by Kaniko initContainers.
	r.HandleFunc("/devops/contexts/{token}", func(w http.ResponseWriter, req *http.Request) {
		token := mux.Vars(req)["token"]
		filePath, ok := svc.ResolveContext(token)
		if !ok {
			http.NotFound(w, req)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		http.ServeFile(w, req, filePath)
	}).Methods("GET")

	r.Handle("/devops/config", protect(http.HandlerFunc(c.handleDevOpsGetConfig))).Methods("GET")
	r.Handle("/devops/settings", protect(http.HandlerFunc(c.handleDevOpsUpdateSettings))).Methods("PUT")
	r.Handle("/devops/registries", protect(http.HandlerFunc(c.handleDevOpsUpsertRegistry))).Methods("POST")
	r.Handle("/devops/registries/{id}", protect(http.HandlerFunc(c.handleDevOpsUpsertRegistry))).Methods("PUT")
	r.Handle("/devops/registries/{id}", protect(http.HandlerFunc(c.handleDevOpsDeleteRegistry))).Methods("DELETE")
	r.Handle("/devops/registries/{id}/test", protect(http.HandlerFunc(c.handleDevOpsTestRegistry))).Methods("POST")
	r.Handle("/devops/registries/{id}/projects", protect(http.HandlerFunc(c.handleDevOpsListProjects))).Methods("GET")
	r.Handle("/devops/registries/{id}/repositories", protect(http.HandlerFunc(c.handleDevOpsListRepositories))).Methods("GET")
	r.Handle("/devops/registries/{id}/tags", protect(http.HandlerFunc(c.handleDevOpsListTags))).Methods("GET")

	r.Handle("/devops/base-images", protect(http.HandlerFunc(c.handleDevOpsAddBaseImage))).Methods("POST")
	r.Handle("/devops/base-images/{id}", protect(http.HandlerFunc(c.handleDevOpsDeleteBaseImage))).Methods("DELETE")

	r.Handle("/devops/tasks", protect(http.HandlerFunc(c.handleDevOpsListTasks))).Methods("GET")
	r.Handle("/devops/tasks", protect(http.HandlerFunc(c.handleDevOpsCreateTask))).Methods("POST")
	r.Handle("/devops/tasks/{id}", protect(http.HandlerFunc(c.handleDevOpsGetTask))).Methods("GET")

	// Cluster-scoped DevOps routes live under /clusters/{clusterName}/ so browsers
	// automatically attach the Path=/clusters/<clusterName> HttpOnly auth cookie in in-cluster mode.
	r.Handle("/clusters/{clusterName}/devops/tasks",
		protect(http.HandlerFunc(c.handleDevOpsCreateTask))).Methods("POST")
	r.Handle("/clusters/{clusterName}/devops/namespaces",
		protect(http.HandlerFunc(c.handleDevOpsListNamespaces))).Methods("GET")
	r.Handle("/clusters/{clusterName}/devops/namespaces/{namespace}/deployments",
		protect(http.HandlerFunc(c.handleDevOpsListDeployments))).Methods("GET")

	// Backwards-compatible aliases.
	r.Handle("/devops/clusters/{clusterName}/namespaces",
		protect(http.HandlerFunc(c.handleDevOpsListNamespaces))).Methods("GET")
	r.Handle("/devops/clusters/{clusterName}/namespaces/{namespace}/deployments",
		protect(http.HandlerFunc(c.handleDevOpsListDeployments))).Methods("GET")
}

func writeDevOpsJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func writeDevOpsError(w http.ResponseWriter, status int, msg string) {
	writeDevOpsJSON(w, status, map[string]string{"error": msg})
}

func (c *HeadlampConfig) handleDevOpsGetConfig(w http.ResponseWriter, _ *http.Request) {
	writeDevOpsJSON(w, http.StatusOK, c.initDevOpsService().ConfigView())
}

func (c *HeadlampConfig) handleDevOpsUpdateSettings(w http.ResponseWriter, r *http.Request) {
	var settings devops.DevOpsSettings
	if err := decodeRequestBody(w, r, &settings); err != nil {
		writeDecodeError(w, err, "Invalid DevOps settings JSON")
		return
	}

	view, err := c.initDevOpsService().UpdateSettings(settings)
	if err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, view)
}

func (c *HeadlampConfig) handleDevOpsUpsertRegistry(w http.ResponseWriter, r *http.Request) {
	var reg devops.RegistryConfig
	if err := decodeRequestBody(w, r, &reg); err != nil {
		writeDecodeError(w, err, "Invalid registry configuration JSON")
		return
	}
	if id := mux.Vars(r)["id"]; id != "" {
		reg.ID = id
	}

	saved, err := c.initDevOpsService().UpsertRegistry(reg)
	if err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, saved)
}

func (c *HeadlampConfig) handleDevOpsDeleteRegistry(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if err := c.initDevOpsService().DeleteRegistry(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeDevOpsError(w, http.StatusNotFound, "registry not found")
			return
		}
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (c *HeadlampConfig) handleDevOpsTestRegistry(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	reg, ok := c.initDevOpsService().GetRegistry(id)
	if !ok {
		writeDevOpsError(w, http.StatusNotFound, "registry not found")
		return
	}

	if err := devops.TestRegistryConnection(r.Context(), reg); err != nil {
		writeDevOpsError(w, http.StatusBadGateway, fmt.Sprintf("连接镜像仓库失败: %v", err))
		return
	}

	writeDevOpsJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "镜像仓库连接与认证成功"})
}

func (c *HeadlampConfig) handleDevOpsListProjects(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	reg, ok := c.initDevOpsService().GetRegistry(id)
	if !ok {
		writeDevOpsError(w, http.StatusNotFound, "registry not found")
		return
	}

	resp, err := devops.ListProjects(r.Context(), reg)
	if err != nil {
		writeDevOpsError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, resp)
}

func (c *HeadlampConfig) handleDevOpsListRepositories(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	reg, ok := c.initDevOpsService().GetRegistry(id)
	if !ok {
		writeDevOpsError(w, http.StatusNotFound, "registry not found")
		return
	}

	query := r.URL.Query().Get("q")
	resp, err := devops.ListRepositories(r.Context(), reg, query)
	if err != nil {
		writeDevOpsError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, resp)
}

func (c *HeadlampConfig) handleDevOpsListTags(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	reg, ok := c.initDevOpsService().GetRegistry(id)
	if !ok {
		writeDevOpsError(w, http.StatusNotFound, "registry not found")
		return
	}

	repo := r.URL.Query().Get("repo")
	resp, err := devops.ListTags(r.Context(), reg, repo)
	if err != nil {
		writeDevOpsError(w, http.StatusBadGateway, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, resp)
}

func (c *HeadlampConfig) handleDevOpsAddBaseImage(w http.ResponseWriter, r *http.Request) {
	var img devops.BaseImagePreset
	if err := decodeRequestBody(w, r, &img); err != nil {
		writeDecodeError(w, err, "Invalid base image JSON")
		return
	}

	saved, err := c.initDevOpsService().AddBaseImage(img)
	if err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, saved)
}

func (c *HeadlampConfig) handleDevOpsDeleteBaseImage(w http.ResponseWriter, r *http.Request) {
	id := mux.Vars(r)["id"]
	if err := c.initDevOpsService().DeleteBaseImage(id); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			writeDevOpsError(w, http.StatusNotFound, "base image not found")
			return
		}
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	writeDevOpsJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func (c *HeadlampConfig) handleDevOpsListTasks(w http.ResponseWriter, _ *http.Request) {
	writeDevOpsJSON(w, http.StatusOK, map[string]any{
		"tasks": c.initDevOpsService().ListTasks(),
	})
}

func (c *HeadlampConfig) handleDevOpsGetTask(w http.ResponseWriter, r *http.Request) {
	task, ok := c.initDevOpsService().GetTask(mux.Vars(r)["id"])
	if !ok {
		writeDevOpsError(w, http.StatusNotFound, "task not found")
		return
	}
	writeDevOpsJSON(w, http.StatusOK, task)
}

func (c *HeadlampConfig) devopsClusterClient(r *http.Request, clusterName string) (kubernetes.Interface, *rest.Config, error) {
	if strings.TrimSpace(clusterName) == "" {
		return nil, nil, errors.New("cluster name is required")
	}

	var (
		kContext *kubeconfig.Context
		err      error
	)

	if supplied := r.Header.Get("KUBECONFIG"); supplied != "" && c.EnableDynamicClusters {
		if c.UseInCluster {
			ownerID, ownerErr := c.statelessRequestOwner(r, supplied)
			if ownerErr != nil {
				return nil, nil, fmt.Errorf("authenticating dynamic cluster owner: %w", ownerErr)
			}
			_, kContext, err = resolveStatelessContextByNameForOwner(clusterName, supplied, ownerID)
			if err != nil {
				return nil, nil, fmt.Errorf("resolving dynamic cluster %q: %w", clusterName, err)
			}
			allowances, allowErr := c.dynamicClusterAllowances()
			if allowErr != nil {
				return nil, nil, allowErr
			}
			if err := kContext.ConfigureSharedDynamic(allowances); err != nil {
				return nil, nil, fmt.Errorf("validating dynamic cluster policy: %w", err)
			}
		} else {
			_, kContext, err = resolveStatelessContextByName(clusterName, supplied)
			if err != nil {
				return nil, nil, fmt.Errorf("resolving dynamic cluster %q: %w", clusterName, err)
			}
		}
	} else {
		kContext, err = c.KubeConfigStore.GetContext(clusterName)
		if err != nil {
			return nil, nil, fmt.Errorf("cluster %q not found: %w", clusterName, err)
		}
	}

	token := auth.BearerTokenValue(r.Header.Get("Authorization"))
	if token == "" {
		token = tokenFromCookie(r, clusterName)
	}
	if token == "" && c.shouldUseUnsafeServiceAccountTokenForContext(kContext) {
		tokenPath := c.ServiceAccountTokenPath
		if tokenPath == "" {
			tokenPath = "/var/run/secrets/kubernetes.io/serviceaccount/token"
		}
		if raw, readErr := os.ReadFile(tokenPath); readErr == nil { //nolint:gosec // configured service account token path
			token = strings.TrimSpace(string(raw))
		}
	}

	restConf, err := kContext.RESTConfig()
	if err != nil {
		return nil, nil, err
	}
	if token != "" {
		restConf.BearerToken = token
		restConf.BearerTokenFile = ""
	}
	cs, err := kubernetes.NewForConfig(restConf)
	if err != nil {
		return nil, nil, err
	}
	return cs, restConf, nil
}

func resolveStatelessContextByName(clusterName, kubeconfigBase64 string) (string, *kubeconfig.Context, error) {
	contexts, _, err := kubeconfig.LoadContextsFromBase64String(kubeconfigBase64, kubeconfig.DynamicCluster)
	if err != nil {
		return "", nil, err
	}
	for i := range contexts {
		if contexts[i].Name == clusterName {
			cp := contexts[i]
			return cp.Name, &cp, nil
		}
	}
	return "", nil, fmt.Errorf("context %q not found in supplied kubeconfig", clusterName)
}

func resolveStatelessContextByNameForOwner(clusterName, kubeconfigBase64, ownerID string) (string, *kubeconfig.Context, error) {
	key, ctxObj, err := resolveStatelessContextByName(clusterName, kubeconfigBase64)
	if err != nil {
		return "", nil, err
	}
	ctxObj.OwnerID = ownerID
	return key, ctxObj, nil
}

func (c *HeadlampConfig) handleDevOpsListNamespaces(w http.ResponseWriter, r *http.Request) {
	clusterName := mux.Vars(r)["clusterName"]
	cs, _, err := c.devopsClusterClient(r, clusterName)
	if err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	list, err := cs.CoreV1().Namespaces().List(ctx, metav1.ListOptions{})
	if err != nil {
		writeDevOpsError(w, http.StatusBadGateway, fmt.Sprintf("获取命名空间失败: %v", err))
		return
	}

	names := make([]string, 0, len(list.Items))
	for _, ns := range list.Items {
		names = append(names, ns.Name)
	}
	sort.Strings(names)
	writeDevOpsJSON(w, http.StatusOK, map[string]any{"namespaces": names})
}

type deploymentSummary struct {
	Name          string `json:"name"`
	Image         string `json:"image"`
	Replicas      int32  `json:"replicas"`
	ContainerPort int32  `json:"containerPort"`
}

func (c *HeadlampConfig) handleDevOpsListDeployments(w http.ResponseWriter, r *http.Request) {
	clusterName := mux.Vars(r)["clusterName"]
	namespace := mux.Vars(r)["namespace"]

	cs, _, err := c.devopsClusterClient(r, clusterName)
	if err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	list, err := cs.AppsV1().Deployments(namespace).List(ctx, metav1.ListOptions{})
	if err != nil {
		writeDevOpsError(w, http.StatusBadGateway, fmt.Sprintf("获取 Deployment 列表失败: %v", err))
		return
	}

	out := make([]deploymentSummary, 0, len(list.Items))
	for _, d := range list.Items {
		var (
			img      string
			port     int32
			replicas int32 = 1
		)
		if d.Spec.Replicas != nil {
			replicas = *d.Spec.Replicas
		}
		if len(d.Spec.Template.Spec.Containers) > 0 {
			img = d.Spec.Template.Spec.Containers[0].Image
			if len(d.Spec.Template.Spec.Containers[0].Ports) > 0 {
				port = d.Spec.Template.Spec.Containers[0].Ports[0].ContainerPort
			}
		}
		out = append(out, deploymentSummary{
			Name:          d.Name,
			Image:         img,
			Replicas:      replicas,
			ContainerPort: port,
		})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	writeDevOpsJSON(w, http.StatusOK, map[string]any{"deployments": out})
}

func (c *HeadlampConfig) handleDevOpsCreateTask(w http.ResponseWriter, r *http.Request) {
	svc := c.initDevOpsService()
	maxBytes := svc.MaxUploadBytes() + (4 << 20)
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)

	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeDevOpsError(w, http.StatusBadRequest, fmt.Sprintf("解析上传表单失败（单文件上限 %d MiB）: %v", svc.ConfigView().MaxUploadMB, err))
		return
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	payloadStr := r.FormValue("payload")
	if strings.TrimSpace(payloadStr) == "" {
		writeDevOpsError(w, http.StatusBadRequest, "missing payload JSON field")
		return
	}

	var taskReq devops.TaskRequest
	if err := json.Unmarshal([]byte(payloadStr), &taskReq); err != nil {
		writeDevOpsError(w, http.StatusBadRequest, fmt.Sprintf("无效的任务配置 JSON: %v", err))
		return
	}
	if err := taskReq.Validate(); err != nil {
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}

	if taskReq.Engine == devops.EngineKaniko {
		if devops.NormalizeImageRef(taskReq.Build.KanikoImage) == "" && svc.ConfigView().DefaultKanikoImage == "" {
			writeDevOpsError(w, http.StatusBadRequest, "未配置内网 Kaniko Executor 镜像，请先在「仓库与基础镜像 → Kaniko 构建默认设置」中配置，或在构建表单中填写")
			return
		}
	}

	// Resolve target registry.
	targetReg, ok := svc.GetRegistry(taskReq.TargetRegistryID)
	if !ok {
		writeDevOpsError(w, http.StatusBadRequest, "目标镜像仓库不存在，请先在「仓库与基础镜像」中配置")
		return
	}

	// Resolve source registry (explicitly selected, matched by baseImage host, or fallback to target registry).
	var sourceReg devops.RegistryConfig
	if taskReq.SourceRegistryID != "" {
		sr, found := svc.GetRegistry(taskReq.SourceRegistryID)
		if !found {
			writeDevOpsError(w, http.StatusBadRequest, "基础镜像所属仓库不存在")
			return
		}
		sourceReg = sr
	} else if matched, found := svc.FindRegistryByImageHost(taskReq.BaseImage); found {
		sourceReg = matched
	} else {
		sourceReg = targetReg
	}

	// Save uploaded artifact to temp file (required for jar/frontend, optional for custom Dockerfile).
	var (
		artifactPath string
		artifactName string
	)
	file, header, fileErr := r.FormFile("file")
	if fileErr != nil {
		if taskReq.ArtifactType != devops.ArtifactCustom {
			writeDevOpsError(w, http.StatusBadRequest, "请先上传构建产物文件（.jar 或前端 .zip/.tar.gz 压缩包）")
			return
		}
	} else {
		defer file.Close()
		artifactName = filepath.Base(header.Filename)
		ext := filepath.Ext(artifactName)
		if strings.HasSuffix(strings.ToLower(artifactName), ".tar.gz") {
			ext = ".tar.gz"
		}
		tmpFile, err := os.CreateTemp("", "headlamp-devops-upload-*"+ext)
		if err != nil {
			writeDevOpsError(w, http.StatusInternalServerError, "无法创建临时上传文件")
			return
		}
		if _, err := io.Copy(tmpFile, file); err != nil {
			_ = tmpFile.Close()
			_ = os.Remove(tmpFile.Name())
			writeDevOpsError(w, http.StatusInternalServerError, fmt.Sprintf("保存上传文件失败: %v", err))
			return
		}
		if err := tmpFile.Close(); err != nil {
			_ = os.Remove(tmpFile.Name())
			writeDevOpsError(w, http.StatusInternalServerError, "写入上传文件失败")
			return
		}
		artifactPath = tmpFile.Name()
	}

	cleanupArtifact := func() {
		if artifactPath != "" {
			_ = os.Remove(artifactPath)
		}
	}

	// Prepare Kubernetes clientsets synchronously while the caller's request credentials are available.
	var (
		kanikoClient  kubernetes.Interface
		kanikoRestCfg *rest.Config
		deployClient  kubernetes.Interface
		err           error
	)

	if taskReq.Engine == devops.EngineKaniko {
		kanikoClient, kanikoRestCfg, err = c.devopsClusterClient(r, taskReq.Build.BuildCluster)
		if err != nil {
			cleanupArtifact()
			writeDevOpsError(w, http.StatusBadRequest, fmt.Sprintf("无法连接 Kaniko 构建集群 %q: %v", taskReq.Build.BuildCluster, err))
			return
		}
	}

	if taskReq.Mode == devops.ModeBuildAndDeploy {
		if taskReq.Engine == devops.EngineKaniko && taskReq.Deploy.Cluster == taskReq.Build.BuildCluster {
			deployClient = kanikoClient
		} else {
			deployClient, _, err = c.devopsClusterClient(r, taskReq.Deploy.Cluster)
			if err != nil {
				cleanupArtifact()
				writeDevOpsError(w, http.StatusBadRequest, fmt.Sprintf("无法连接目标部署集群 %q: %v", taskReq.Deploy.Cluster, err))
				return
			}
		}
	}

	targetHost, err := targetReg.Host()
	if err != nil {
		cleanupArtifact()
		writeDevOpsError(w, http.StatusBadRequest, err.Error())
		return
	}
	targetImage := fmt.Sprintf("%s/%s:%s", targetHost, strings.Trim(strings.TrimSpace(taskReq.TargetRepository), "/"), strings.TrimSpace(taskReq.TargetTag))

	task := svc.CreateTask(taskReq, artifactName, targetImage)

	baseCtx := c.ServerCtx
	if baseCtx == nil {
		baseCtx = context.Background()
	}

	go func() {
		defer cleanupArtifact()
		runDevOpsTask(baseCtx, svc, task.ID, taskReq, sourceReg, targetReg, artifactPath, artifactName, kanikoClient, kanikoRestCfg, deployClient)
	}()

	writeDevOpsJSON(w, http.StatusAccepted, task)
}

func runDevOpsTask(
	ctx context.Context,
	svc *devops.Service,
	taskID string,
	req devops.TaskRequest,
	sourceReg devops.RegistryConfig,
	targetReg devops.RegistryConfig,
	artifactPath string,
	artifactName string,
	kanikoClient kubernetes.Interface,
	kanikoRestCfg *rest.Config,
	deployClient kubernetes.Interface,
) {
	logf := func(format string, args ...any) {
		svc.AppendLog(taskID, format, args...)
	}

	failTask := func(err error) {
		now := time.Now().UTC()
		logf("任务失败：%v", err)
		svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
			t.Status = devops.TaskStatusFailed
			t.Step = "failed"
			t.Error = err.Error()
			t.FinishedAt = &now
		})
	}

	svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
		t.Status = devops.TaskStatusRunning
		t.Step = "building"
	})

	var (
		builtImage string
		digestStr  string
	)

	switch req.Engine {
	case devops.EngineOCI:
		res, err := devops.BuildAndPushOCI(ctx, sourceReg, targetReg, req, artifactPath, logf)
		if err != nil {
			failTask(err)
			return
		}
		builtImage = res.TargetImage
		digestStr = res.Digest

	case devops.EngineKaniko:
		res, err := devops.BuildAndPushKaniko(ctx, svc, kanikoClient, kanikoRestCfg, &sourceReg, targetReg, req, taskID, artifactPath, artifactName, logf)
		if err != nil {
			failTask(err)
			return
		}
		builtImage = res.TargetImage

	default:
		failTask(fmt.Errorf("unsupported engine %q", req.Engine))
		return
	}

	svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
		t.TargetImage = builtImage
		t.ImageDigest = digestStr
	})

	if req.Mode == devops.ModeBuildAndDeploy {
		svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
			t.Step = "deploying"
		})
		logf("开始发版部署到集群 %s / 命名空间 %s ...", req.Deploy.Cluster, req.Deploy.Namespace)

		depRes, err := devops.DeployWorkload(ctx, deployClient, targetReg, builtImage, req.Deploy, logf)
		if err != nil {
			failTask(err)
			return
		}
		svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
			t.DeploymentName = depRes.DeploymentName
			t.ServiceName = depRes.ServiceName
		})
	}

	now := time.Now().UTC()
	logf("全部流程已完成！")
	svc.UpdateTask(taskID, func(t *devops.TaskRecord) {
		t.Status = devops.TaskStatusSucceeded
		t.Step = "completed"
		t.FinishedAt = &now
	})
}
