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
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go"
	ocispecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"github.com/stretchr/testify/require"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
)

// mockRegistryServer implements enough of OCI Distribution / Docker Registry v2
// plus Harbor v2 REST APIs to test listing, OCI layer pushing, and cross-repo mounting.
type mockRegistryServer struct {
	mu        sync.Mutex
	blobs     map[string][]byte // digest -> bytes
	uploads   map[string][]byte // uploadID -> buffer
	manifests map[string][]byte // "repo:ref" -> bytes
	mediaType map[string]string // "repo:ref" -> content-type
	repos     map[string]map[string]bool
	server    *httptest.Server
}

func newMockRegistryServer(t *testing.T) *mockRegistryServer {
	t.Helper()

	m := &mockRegistryServer{
		blobs:     make(map[string][]byte),
		uploads:   make(map[string][]byte),
		manifests: make(map[string][]byte),
		mediaType: make(map[string]string),
		repos:     make(map[string]map[string]bool),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/v2.0/projects", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]harborProject{{Name: "library"}})
	})
	mux.HandleFunc("/api/v2.0/projects/library/repositories", func(w http.ResponseWriter, r *http.Request) {
		m.mu.Lock()
		defer m.mu.Unlock()
		var out []harborRepository
		for repo := range m.repos {
			out = append(out, harborRepository{Name: repo})
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(out)
	})
	mux.HandleFunc("/v2/", m.handleV2)

	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockRegistryServer) seedBaseImage(t *testing.T, repo, tag string) {
	t.Helper()

	// Seed a tiny base layer tar.gz.
	var layerBuf bytes.Buffer
	gz := gzip.NewWriter(&layerBuf)
	tw := tar.NewWriter(gz)
	require.NoError(t, tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     "etc/os-release",
		Mode:     0o644,
		Size:     4,
	}))
	_, err := tw.Write([]byte("base"))
	require.NoError(t, err)
	require.NoError(t, tw.Close())
	require.NoError(t, gz.Close())

	layerBytes := layerBuf.Bytes()
	layerDigest := digest.FromBytes(layerBytes)

	cfg := ocispecv1.Image{
		Platform: ocispecv1.Platform{OS: "linux", Architecture: "amd64"},
		Config: ocispecv1.ImageConfig{
			Env: []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"},
		},
		RootFS: ocispecv1.RootFS{
			Type:    "layers",
			DiffIDs: []digest.Digest{digest.FromBytes([]byte("base-uncompressed"))},
		},
	}
	cfgBytes, err := json.Marshal(&cfg)
	require.NoError(t, err)
	cfgDigest := digest.FromBytes(cfgBytes)

	manifest := ocispecv1.Manifest{
		Versioned: ocispec.Versioned{SchemaVersion: 2},
		MediaType: dockerManifestMediaType,
		Config: ocispecv1.Descriptor{
			MediaType: dockerConfigMediaType,
			Digest:    cfgDigest,
			Size:      int64(len(cfgBytes)),
		},
		Layers: []ocispecv1.Descriptor{
			{
				MediaType: dockerLayerGzipMediaType,
				Digest:    layerDigest,
				Size:      int64(len(layerBytes)),
			},
		},
	}
	manifestBytes, err := json.Marshal(&manifest)
	require.NoError(t, err)

	m.mu.Lock()
	defer m.mu.Unlock()
	m.blobs[layerDigest.String()] = layerBytes
	m.blobs[cfgDigest.String()] = cfgBytes
	m.manifests[repo+":"+tag] = manifestBytes
	m.mediaType[repo+":"+tag] = dockerManifestMediaType
	if m.repos[repo] == nil {
		m.repos[repo] = map[string]bool{}
	}
	m.repos[repo][tag] = true
}

func (m *mockRegistryServer) handleV2(w http.ResponseWriter, r *http.Request) {
	p := strings.TrimPrefix(r.URL.Path, "/v2/")
	if p == "" {
		w.WriteHeader(http.StatusOK)
		return
	}
	if p == "_catalog" {
		m.mu.Lock()
		var list []string
		for repo := range m.repos {
			list = append(list, repo)
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"repositories": list})
		return
	}

	if idx := strings.Index(p, "/tags/list"); idx > 0 {
		repo := p[:idx]
		m.mu.Lock()
		var tags []string
		for tag := range m.repos[repo] {
			tags = append(tags, tag)
		}
		m.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"name": repo, "tags": tags})
		return
	}

	if idx := strings.Index(p, "/blobs/uploads/"); idx > 0 {
		repo := p[:idx]
		rest := p[idx+len("/blobs/uploads/"):]

		switch r.Method {
		case http.MethodPost:
			if mount := r.URL.Query().Get("mount"); mount != "" {
				m.mu.Lock()
				_, exists := m.blobs[mount]
				m.mu.Unlock()
				if exists {
					w.Header().Set("Location", "/v2/"+repo+"/blobs/"+mount)
					w.Header().Set("Docker-Content-Digest", mount)
					w.WriteHeader(http.StatusCreated)
					return
				}
			}
			id := "u-" + digest.FromString(time.Now().String() + repo).Hex()[:10]
			m.mu.Lock()
			m.uploads[id] = nil
			m.mu.Unlock()
			w.Header().Set("Location", "/v2/"+repo+"/blobs/uploads/"+id)
			w.WriteHeader(http.StatusAccepted)
			return

		case http.MethodPatch:
			data, _ := io.ReadAll(r.Body)
			m.mu.Lock()
			m.uploads[rest] = append(m.uploads[rest], data...)
			m.mu.Unlock()
			w.Header().Set("Location", "/v2/"+repo+"/blobs/uploads/"+rest)
			w.WriteHeader(http.StatusAccepted)
			return

		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			dgst := r.URL.Query().Get("digest")
			m.mu.Lock()
			full := append(m.uploads[rest], data...)
			delete(m.uploads, rest)
			m.blobs[dgst] = full
			m.mu.Unlock()
			w.Header().Set("Docker-Content-Digest", dgst)
			w.WriteHeader(http.StatusCreated)
			return
		}
	}

	if idx := strings.Index(p, "/blobs/"); idx > 0 {
		dgst := p[idx+len("/blobs/"):]
		m.mu.Lock()
		data, ok := m.blobs[dgst]
		m.mu.Unlock()
		if !ok {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Docker-Content-Digest", dgst)
		w.Header().Set("Content-Length", string(rune(0)))
		w.Header().Del("Content-Length")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/octet-stream")
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(data)
		return
	}

	if idx := strings.Index(p, "/manifests/"); idx > 0 {
		repo := p[:idx]
		ref := p[idx+len("/manifests/"):]
		key := repo + ":" + ref

		switch r.Method {
		case http.MethodGet, http.MethodHead:
			m.mu.Lock()
			data, ok := m.manifests[key]
			mt := m.mediaType[key]
			m.mu.Unlock()
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.Header().Set("Content-Type", mt)
			w.Header().Set("Docker-Content-Digest", digest.FromBytes(data).String())
			w.WriteHeader(http.StatusOK)
			if r.Method == http.MethodGet {
				_, _ = w.Write(data)
			}
			return

		case http.MethodPut:
			data, _ := io.ReadAll(r.Body)
			dgst := digest.FromBytes(data).String()
			m.mu.Lock()
			m.manifests[key] = data
			m.manifests[repo+":"+dgst] = data
			m.mediaType[key] = r.Header.Get("Content-Type")
			if m.repos[repo] == nil {
				m.repos[repo] = map[string]bool{}
			}
			m.repos[repo][ref] = true
			m.mu.Unlock()
			w.Header().Set("Docker-Content-Digest", dgst)
			w.WriteHeader(http.StatusCreated)
			return
		}
	}

	w.WriteHeader(http.StatusNotFound)
}

func TestOCIBuilder_JARAndFrontend(t *testing.T) {
	mock := newMockRegistryServer(t)
	mock.seedBaseImage(t, "library/temurin", "17-jre")
	mock.seedBaseImage(t, "library/nginx", "alpine")

	reg := RegistryConfig{
		ID:        "reg-1",
		Name:      "local-harbor",
		URL:       mock.server.URL,
		Type:      RegistryTypeHarbor,
		PlainHTTP: true,
	}

	// Verify registry ping, Harbor project/repo listing, and tag listing.
	require.NoError(t, TestRegistryConnection(context.Background(), reg))
	projResp, err := ListProjects(context.Background(), reg)
	require.NoError(t, err)
	require.Equal(t, RegistryTypeHarbor, projResp.Source)
	require.Equal(t, []string{"library"}, projResp.Projects)

	repoResp, err := ListRepositories(context.Background(), reg, "")
	require.NoError(t, err)
	require.Equal(t, RegistryTypeHarbor, repoResp.Source)
	require.Contains(t, repoResp.Repositories, "library/temurin")

	tagResp, err := ListTags(context.Background(), reg, "library/temurin")
	require.NoError(t, err)
	require.Equal(t, []string{"17-jre"}, tagResp.Tags)

	// 1. Test JAR OCI build & push.
	jarPath := filepath.Join(t.TempDir(), "demo.jar")
	require.NoError(t, os.WriteFile(jarPath, []byte("PK-fake-jar-bytes"), 0o600))

	jarReq := TaskRequest{
		Engine:           EngineOCI,
		Mode:             ModeBuildOnly,
		ArtifactType:     ArtifactJAR,
		SourceRegistryID: reg.ID,
		TargetRegistryID: reg.ID,
		BaseImage:        "library/temurin:17-jre",
		TargetRepository: "apps/demo-api",
		TargetTag:        "v1.0.0",
		Build: BuildOptions{
			JavaOpts:  "-Xms128m -Xmx256m",
			ExtraArgs: "--spring.profiles.active=prod",
			AppPort:   8081,
			WorkDir:   "/opt/app",
			Env:       []EnvVar{{Name: "TZ", Value: "Asia/Shanghai"}},
		},
	}
	require.NoError(t, jarReq.Validate())

	res, err := BuildAndPushOCI(context.Background(), reg, reg, jarReq, jarPath, func(string, ...any) {})
	require.NoError(t, err)
	require.NotEmpty(t, res.Digest)

	// Inspect pushed manifest & image config.
	rawManifest := mock.manifests["apps/demo-api:v1.0.0"]
	require.NotEmpty(t, rawManifest)
	var pushedManifest ocispecv1.Manifest
	require.NoError(t, json.Unmarshal(rawManifest, &pushedManifest))
	require.Len(t, pushedManifest.Layers, 2)

	var pushedCfg ocispecv1.Image
	require.NoError(t, json.Unmarshal(mock.blobs[pushedManifest.Config.Digest.String()], &pushedCfg))
	require.Equal(t, "/opt/app", pushedCfg.Config.WorkingDir)
	require.Equal(t, []string{"java", "-Xms128m", "-Xmx256m", "-jar", "/opt/app/app.jar", "--spring.profiles.active=prod"}, pushedCfg.Config.Entrypoint)
	require.Contains(t, pushedCfg.Config.Env, "TZ=Asia/Shanghai")
	require.Contains(t, pushedCfg.Config.ExposedPorts, "8081/tcp")

	// 2. Test Frontend zip OCI build & push (with top-level dist/ stripping + SPA nginx conf).
	zipPath := filepath.Join(t.TempDir(), "web-dist.zip")
	zf, err := os.Create(zipPath)
	require.NoError(t, err)
	zw := zip.NewWriter(zf)
	w1, err := zw.Create("dist/index.html")
	require.NoError(t, err)
	_, err = w1.Write([]byte("<h1>hello</h1>"))
	require.NoError(t, err)
	w2, err := zw.Create("dist/assets/app.js")
	require.NoError(t, err)
	_, err = w2.Write([]byte("console.log(1)"))
	require.NoError(t, err)
	require.NoError(t, zw.Close())
	require.NoError(t, zf.Close())

	feReq := TaskRequest{
		Engine:           EngineOCI,
		Mode:             ModeBuildOnly,
		ArtifactType:     ArtifactFrontend,
		SourceRegistryID: reg.ID,
		TargetRegistryID: reg.ID,
		BaseImage:        "library/nginx:alpine",
		TargetRepository: "apps/demo-web",
		TargetTag:        "v2.0.0",
		Build: BuildOptions{
			NginxRoot:   "/usr/share/nginx/html",
			SPAFallback: true,
			AppPort:     80,
		},
	}
	require.NoError(t, feReq.Validate())

	feRes, err := BuildAndPushOCI(context.Background(), reg, reg, feReq, zipPath, func(string, ...any) {})
	require.NoError(t, err)
	require.NotEmpty(t, feRes.Digest)

	var feManifest ocispecv1.Manifest
	require.NoError(t, json.Unmarshal(mock.manifests["apps/demo-web:v2.0.0"], &feManifest))
	require.Len(t, feManifest.Layers, 2)

	// Verify repacked layer stripped top-level "dist/" and injected nginx SPA config.
	gzr, err := gzip.NewReader(bytes.NewReader(mock.blobs[feManifest.Layers[1].Digest.String()]))
	require.NoError(t, err)
	tr := tar.NewReader(gzr)
	files := map[string]string{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		require.NoError(t, err)
		if hdr.Typeflag == tar.TypeReg {
			b, readErr := io.ReadAll(tr)
			require.NoError(t, readErr)
			files[hdr.Name] = string(b)
		}
	}
	require.Equal(t, "<h1>hello</h1>", files["usr/share/nginx/html/index.html"])
	require.Equal(t, "console.log(1)", files["usr/share/nginx/html/assets/app.js"])
	require.Contains(t, files["etc/nginx/conf.d/default.conf"], "try_files $uri $uri/ /index.html;")
}

func TestDeployWorkload_CreateAndUpdate(t *testing.T) {
	cs := fake.NewSimpleClientset()
	reg := RegistryConfig{
		URL:      "https://harbor.internal",
		Username: "robot",
		Password: "secret",
	}

	opts := DeployOptions{
		Cluster:          "main",
		Namespace:        "demo",
		AppName:          "orders-api",
		Replicas:         2,
		ContainerPort:    8080,
		CreatePullSecret: true,
		CreateService:    true,
		ServiceType:      "NodePort",
		ServicePort:      80,
		CPURequest:       "100m",
		MemoryLimit:      "512Mi",
		Env:              []EnvVar{{Name: "SPRING_PROFILES_ACTIVE", Value: "prod"}},
	}

	res, err := DeployWorkload(context.Background(), cs, reg, "harbor.internal/apps/orders-api:v1", opts, func(string, ...any) {})
	require.NoError(t, err)
	require.Equal(t, "orders-api", res.DeploymentName)
	require.Equal(t, "orders-api", res.ServiceName)
	require.Equal(t, "orders-api-regcred", res.PullSecretName)

	dep, err := cs.AppsV1().Deployments("demo").Get(context.Background(), "orders-api", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, int32(2), *dep.Spec.Replicas)
	require.Equal(t, "harbor.internal/apps/orders-api:v1", dep.Spec.Template.Spec.Containers[0].Image)
	require.Len(t, dep.Spec.Template.Spec.ImagePullSecrets, 1)

	svc, err := cs.CoreV1().Services("demo").Get(context.Background(), "orders-api", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, corev1.ServiceTypeNodePort, svc.Spec.Type)

	// Rolling update with new image tag.
	opts.Replicas = 3
	_, err = DeployWorkload(context.Background(), cs, reg, "harbor.internal/apps/orders-api:v2", opts, func(string, ...any) {})
	require.NoError(t, err)
	dep, err = cs.AppsV1().Deployments("demo").Get(context.Background(), "orders-api", metav1.GetOptions{})
	require.NoError(t, err)
	require.Equal(t, int32(3), *dep.Spec.Replicas)
	require.Equal(t, "harbor.internal/apps/orders-api:v2", dep.Spec.Template.Spec.Containers[0].Image)
}

func TestKanikoBuilder_CreatesJobAndCleansSecrets(t *testing.T) {
	svc, err := NewService("", t.TempDir(), "")
	require.NoError(t, err)

	cs := fake.NewSimpleClientset()
	reg := RegistryConfig{
		ID:              "reg-1",
		Name:            "harbor",
		URL:             "http://harbor.local:5000",
		PlainHTTP:       true,
		InsecureSkipTLS: true,
		Username:        "admin",
		Password:        "pass",
	}

	jarPath := filepath.Join(t.TempDir(), "tiny.jar")
	require.NoError(t, os.WriteFile(jarPath, []byte("tiny"), 0o600))

	req := TaskRequest{
		Engine:           EngineKaniko,
		Mode:             ModeBuildOnly,
		ArtifactType:     ArtifactJAR,
		TargetRegistryID: reg.ID,
		BaseImage:        "harbor.local:5000/library/temurin:17-jre",
		TargetRepository: "apps/demo",
		TargetTag:        "v1",
		Build: BuildOptions{
			BuildCluster:   "main",
			BuildNamespace: "devops",
			KanikoImage:    "harbor.local:5000/kaniko/executor:v1.23.2",
		},
	}

	// Simulate Kubernetes marking the created Job as Succeeded shortly after creation.
	go func() {
		for i := 0; i < 40; i++ {
			time.Sleep(100 * time.Millisecond)
			jobs, err := cs.BatchV1().Jobs("devops").List(context.Background(), metav1.ListOptions{})
			if err == nil && len(jobs.Items) > 0 {
				job := jobs.Items[0].DeepCopy()
				job.Status = batchv1.JobStatus{Succeeded: 1}
				_, _ = cs.BatchV1().Jobs("devops").UpdateStatus(context.Background(), job, metav1.UpdateOptions{})
				return
			}
		}
	}()

	res, err := BuildAndPushKaniko(context.Background(), svc, cs, nil, &reg, reg, req, "task-abc12345", jarPath, "tiny.jar", func(string, ...any) {})
	require.NoError(t, err)
	require.Equal(t, "harbor.local:5000/apps/demo:v1", res.TargetImage)
	require.Equal(t, "headlamp-build-abc12345", res.JobName)

	job, err := cs.BatchV1().Jobs("devops").Get(context.Background(), "headlamp-build-abc12345", metav1.GetOptions{})
	require.NoError(t, err)
	require.Len(t, job.Spec.Template.Spec.ImagePullSecrets, 1)

	// Verify temporary auth secret and context configmap were cleaned up.
	secrets, err := cs.CoreV1().Secrets("devops").List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, secrets.Items)
	cms, err := cs.CoreV1().ConfigMaps("devops").List(context.Background(), metav1.ListOptions{})
	require.NoError(t, err)
	require.Empty(t, cms.Items)
}

func TestService_PresetAndUserPersistence(t *testing.T) {
	dir := t.TempDir()
	presetFile := filepath.Join(dir, "preset.json")
	presetJSON := `{
		"defaultKanikoImage": "harbor.local/kaniko/executor:v1.23.2",
		"registries": [{"id": "corp-harbor", "name": "Corp Harbor", "url": "https://harbor.local", "type": "harbor", "username": "u", "password": "secret"}],
		"baseImages": [{"id": "jdk17", "name": "JDK 17", "image": "harbor.local/base/temurin:17-jre", "artifactType": "jar", "defaultPort": 8080}]
	}`
	require.NoError(t, os.WriteFile(presetFile, []byte(presetJSON), 0o600))

	dataDir := filepath.Join(dir, "data")
	svc, err := NewService(presetFile, dataDir, "")
	require.NoError(t, err)

	view := svc.ConfigView()
	require.Len(t, view.Registries, 1)
	require.True(t, view.Registries[0].ReadOnly)
	require.True(t, view.Registries[0].HasPassword)
	require.Empty(t, view.Registries[0].Password)

	// Cannot delete preset registry.
	require.Error(t, svc.DeleteRegistry("corp-harbor"))

	// Add user registry & reload service to verify persistence.
	added, err := svc.UpsertRegistry(RegistryConfig{
		Name:     "Team Registry",
		URL:      "http://10.0.0.10:5000",
		Type:     RegistryTypeStandard,
		Username: "dev",
		Password: "pw",
	})
	require.NoError(t, err)
	require.Empty(t, added.Password)
	require.True(t, added.HasPassword)

	svc2, err := NewService(presetFile, dataDir, "")
	require.NoError(t, err)
	require.Len(t, svc2.ConfigView().Registries, 2)
	full, ok := svc2.GetRegistry(added.ID)
	require.True(t, ok)
	require.Equal(t, "pw", full.Password)

	// Newly created task must marshal logs as [] rather than null.
	createdTask := svc2.CreateTask(TaskRequest{
		Engine:       EngineOCI,
		Mode:         ModeBuildOnly,
		ArtifactType: ArtifactJAR,
	}, "demo.jar", "harbor.local/apps/demo:v1")
	taskJSON, err := json.Marshal(createdTask)
	require.NoError(t, err)
	require.Contains(t, string(taskJSON), `"logs":[]`)

	// Persist a completed task and a running task, then reload Service to verify persistence
	// and automatic interruption marking on restart.
	svc2.AppendLog(createdTask.ID, "build completed")
	svc2.UpdateTask(createdTask.ID, func(tk *TaskRecord) {
		tk.Status = TaskStatusSucceeded
		tk.Step = "completed"
	})
	runningTask := svc2.CreateTask(TaskRequest{
		Engine:       EngineKaniko,
		Mode:         ModeBuildAndDeploy,
		ArtifactType: ArtifactJAR,
	}, "in-flight.jar", "harbor.local/apps/in-flight:v1")
	svc2.UpdateTask(runningTask.ID, func(tk *TaskRecord) {
		tk.Status = TaskStatusRunning
		tk.Step = "building"
	})

	svc3, err := NewService(presetFile, dataDir, "")
	require.NoError(t, err)

	reloadedDone, ok := svc3.GetTask(createdTask.ID)
	require.True(t, ok)
	require.Equal(t, TaskStatusSucceeded, reloadedDone.Status)
	require.Len(t, reloadedDone.Logs, 1)
	require.Contains(t, reloadedDone.Logs[0], "build completed")

	reloadedRunning, ok := svc3.GetTask(runningTask.ID)
	require.True(t, ok)
	require.Equal(t, TaskStatusFailed, reloadedRunning.Status)
	require.Equal(t, "interrupted", reloadedRunning.Step)
	require.NotNil(t, reloadedRunning.FinishedAt)
}

func TestService_KanikoSettingsDefaultsAndPersistence(t *testing.T) {
	// Fresh service has no public Kaniko/Helper defaults.
	freshDir := t.TempDir()
	freshSvc, err := NewService("", freshDir, "")
	require.NoError(t, err)
	freshView := freshSvc.ConfigView()
	require.Empty(t, freshView.DefaultKanikoImage)
	require.Empty(t, freshView.DefaultHelperImage)
	require.Equal(t, DefaultBuildNamespace, freshView.DefaultBuildNamespace)

	// BuildAndPushKaniko must fail clearly when no Kaniko image is configured.
	cs := fake.NewSimpleClientset()
	reg := RegistryConfig{ID: "r1", Name: "harbor", URL: "http://harbor.local:5000", PlainHTTP: true}
	_, err = BuildAndPushKaniko(context.Background(), freshSvc, cs, nil, &reg, reg, TaskRequest{
		Engine:           EngineKaniko,
		Mode:             ModeBuildOnly,
		ArtifactType:     ArtifactJAR,
		TargetRegistryID: reg.ID,
		BaseImage:        "harbor.local:5000/library/temurin:17-jre",
		TargetRepository: "apps/demo",
		TargetTag:        "v1",
		Build:            BuildOptions{BuildCluster: "main"},
	}, "task-empty-kaniko", "", "tiny.jar", func(string, ...any) {})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Kaniko Executor")

	// CLI flags override preset defaults.
	dir := t.TempDir()
	presetFile := filepath.Join(dir, "preset.json")
	require.NoError(t, os.WriteFile(presetFile, []byte(`{
		"defaultKanikoImage": "harbor.local/preset/executor:v1.23.2",
		"defaultHelperImage": "harbor.local/preset/busybox:latest"
	}`), 0o600))

	dataDir := filepath.Join(dir, "data")
	opts := ServiceOptions{
		PresetFile:         presetFile,
		DataDir:            dataDir,
		DefaultKanikoImage: "docker pull harbor.local/cli/executor:v1.23.2",
		DefaultHelperImage: "harbor.local/cli/busybox:1.36",
	}
	svc, err := NewServiceWithOptions(opts)
	require.NoError(t, err)
	v := svc.ConfigView()
	require.Equal(t, "harbor.local/cli/executor:v1.23.2", v.DefaultKanikoImage)
	require.Equal(t, "harbor.local/cli/busybox:1.36", v.DefaultHelperImage)

	// User-saved settings override CLI flags and persist across restarts (including clearing helper image).
	updated, err := svc.UpdateSettings(DevOpsSettings{
		DefaultKanikoImage:         "docker pull harbor.local/ui/executor:v1.24.0",
		DefaultHelperImage:         "",
		DefaultBuildNamespace:      "cicd",
		DefaultBuildServiceAccount: "kaniko-sa",
		ContextServerURL:           "http://headlamp.kube-system.svc:80",
	})
	require.NoError(t, err)
	require.Equal(t, "harbor.local/ui/executor:v1.24.0", updated.DefaultKanikoImage)
	require.Empty(t, updated.DefaultHelperImage)
	require.Equal(t, "cicd", updated.DefaultBuildNamespace)
	require.Equal(t, "kaniko-sa", updated.DefaultBuildServiceAccount)
	require.Equal(t, "http://headlamp.kube-system.svc:80", updated.ContextServerURL)

	reloaded, err := NewServiceWithOptions(opts)
	require.NoError(t, err)
	rv := reloaded.ConfigView()
	require.Equal(t, "harbor.local/ui/executor:v1.24.0", rv.DefaultKanikoImage)
	require.Empty(t, rv.DefaultHelperImage)
	require.Equal(t, "cicd", rv.DefaultBuildNamespace)
	require.Equal(t, "kaniko-sa", rv.DefaultBuildServiceAccount)
	require.Equal(t, "http://headlamp.kube-system.svc:80", rv.ContextServerURL)
}
