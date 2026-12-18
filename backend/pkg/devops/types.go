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

// Package devops provides air-gapped container image building (pure-Go OCI layer
// appending and Kubernetes Kaniko Jobs), private registry browsing (Harbor and
// Docker Registry v2), and Kubernetes workload deployment for Headlamp.
package devops

import (
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

const (
	// EngineOCI appends an application layer directly onto a base image from a
	// private registry via OCI Distribution APIs without Docker or privileges.
	EngineOCI = "oci"
	// EngineKaniko runs a Kubernetes Kaniko Job to execute a full Dockerfile build.
	EngineKaniko = "kaniko"

	// ArtifactJAR packages a Java JAR file onto a JRE/JDK base image.
	ArtifactJAR = "jar"
	// ArtifactFrontend packages a built frontend archive (.zip / .tar.gz) onto an Nginx base image.
	ArtifactFrontend = "frontend"
	// ArtifactCustom runs a user-supplied Dockerfile (Kaniko engine).
	ArtifactCustom = "custom"

	// ModeBuildOnly builds and pushes the image without touching Kubernetes workloads.
	ModeBuildOnly = "build-only"
	// ModeBuildAndDeploy builds, pushes, and creates/updates a Kubernetes Deployment (and optional Service).
	ModeBuildAndDeploy = "build-and-deploy"

	// RegistryTypeHarbor uses Harbor v2 REST APIs with Registry v2 fallback.
	RegistryTypeHarbor = "harbor"
	// RegistryTypeStandard uses standard Docker Registry / OCI Distribution v2 APIs.
	RegistryTypeStandard = "registry"

	// TaskStatusPending indicates the task is queued.
	TaskStatusPending = "pending"
	// TaskStatusRunning indicates the task is actively building or deploying.
	TaskStatusRunning = "running"
	// TaskStatusSucceeded indicates all requested stages completed.
	TaskStatusSucceeded = "succeeded"
	// TaskStatusFailed indicates the task failed.
	TaskStatusFailed = "failed"

	// DefaultMaxUploadMB is the default maximum artifact upload size in MiB.
	DefaultMaxUploadMB = 512
	// DefaultKanikoImage is intentionally empty so air-gapped environments never
	// accidentally attempt to pull a public Kaniko executor image.
	DefaultKanikoImage = ""
	// DefaultHelperImage is intentionally empty so Kaniko large-context uploads
	// reuse the selected intranet base image unless overridden.
	DefaultHelperImage = ""
	// DefaultBuildNamespace is the default namespace for Kaniko build Jobs.
	DefaultBuildNamespace = "default"
)

// RegistryConfig describes a private container registry (Harbor or Docker Registry v2).
type RegistryConfig struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	URL             string `json:"url"`
	Type            string `json:"type"` // "harbor" or "registry"
	Username        string `json:"username,omitempty"`
	Password        string `json:"password,omitempty"`
	HasPassword     bool   `json:"hasPassword,omitempty"`
	PlainHTTP       bool   `json:"plainHTTP,omitempty"`
	InsecureSkipTLS bool   `json:"insecureSkipTLS,omitempty"`
	CACertPEM       string `json:"caCertPEM,omitempty"`
	ReadOnly        bool   `json:"readOnly,omitempty"`
}

// Redacted returns a copy safe to send to browsers without exposing the password.
func (r RegistryConfig) Redacted() RegistryConfig {
	out := r
	out.HasPassword = r.Password != ""
	out.Password = ""
	return out
}

// Host extracts the registry host[:port] from URL.
func (r RegistryConfig) Host() (string, error) {
	raw := strings.TrimSpace(r.URL)
	if raw == "" {
		return "", errors.New("registry url is empty")
	}

	if !strings.Contains(raw, "://") {
		if r.PlainHTTP {
			raw = "http://" + raw
		} else {
			raw = "https://" + raw
		}
	}

	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid registry url %q", r.URL)
	}

	return u.Host, nil
}

// Scheme returns "http" or "https" for this registry.
func (r RegistryConfig) Scheme() string {
	raw := strings.TrimSpace(strings.ToLower(r.URL))
	if strings.HasPrefix(raw, "http://") || r.PlainHTTP {
		return "http"
	}

	return "https"
}

// BaseImagePreset is a curated base image entry selectable in the DevOps UI.
type BaseImagePreset struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Image        string `json:"image"`
	ArtifactType string `json:"artifactType"` // "jar", "frontend", "any"
	RegistryID   string `json:"registryId,omitempty"`
	Description  string `json:"description,omitempty"`
	DefaultPort  int32  `json:"defaultPort,omitempty"`
	WorkDir      string `json:"workDir,omitempty"`
	ReadOnly     bool   `json:"readOnly,omitempty"`
}

// DevOpsSettings stores user-configurable Kaniko build defaults persisted in devops-state.json.
type DevOpsSettings struct {
	DefaultKanikoImage         string `json:"defaultKanikoImage,omitempty"`
	DefaultHelperImage         string `json:"defaultHelperImage,omitempty"`
	DefaultBuildNamespace      string `json:"defaultBuildNamespace,omitempty"`
	DefaultBuildServiceAccount string `json:"defaultBuildServiceAccount,omitempty"`
	ContextServerURL           string `json:"contextServerURL,omitempty"`
}

// PresetConfig is the optional operator-supplied JSON file loaded via -devops-config.
type PresetConfig struct {
	Registries                 []RegistryConfig  `json:"registries,omitempty"`
	BaseImages                 []BaseImagePreset `json:"baseImages,omitempty"`
	DefaultKanikoImage         string            `json:"defaultKanikoImage,omitempty"`
	DefaultHelperImage         string            `json:"defaultHelperImage,omitempty"`
	DefaultBuildNamespace      string            `json:"defaultBuildNamespace,omitempty"`
	DefaultBuildServiceAccount string            `json:"defaultBuildServiceAccount,omitempty"`
	ContextServerURL           string            `json:"contextServerURL,omitempty"`
	MaxUploadMB                int64             `json:"maxUploadMB,omitempty"`
}

// DevOpsConfigView is returned to the frontend from GET /devops/config.
type DevOpsConfigView struct {
	Registries                 []RegistryConfig  `json:"registries"`
	BaseImages                 []BaseImagePreset `json:"baseImages"`
	DefaultKanikoImage         string            `json:"defaultKanikoImage"`
	DefaultHelperImage         string            `json:"defaultHelperImage"`
	DefaultBuildNamespace      string            `json:"defaultBuildNamespace"`
	DefaultBuildServiceAccount string            `json:"defaultBuildServiceAccount,omitempty"`
	ContextServerURL           string            `json:"contextServerURL,omitempty"`
	MaxUploadMB                int64             `json:"maxUploadMB"`
}

// EnvVar represents a container environment variable.
type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// BuildOptions controls how the artifact is packaged into an image.
type BuildOptions struct {
	// JAR options
	JavaOpts  string `json:"javaOpts,omitempty"`
	ExtraArgs string `json:"extraArgs,omitempty"`
	WorkDir   string `json:"workDir,omitempty"`
	AppPort   int32  `json:"appPort,omitempty"`

	// Frontend options
	NginxRoot       string `json:"nginxRoot,omitempty"`
	SPAFallback     bool   `json:"spaFallback"`
	CustomNginxConf string `json:"customNginxConf,omitempty"`

	// Common container env baked into the image
	Env []EnvVar `json:"env,omitempty"`

	// Architecture for multi-arch base image selection (defaults to linux/amd64)
	TargetArch string `json:"targetArch,omitempty"`

	// Kaniko options
	KanikoImage         string `json:"kanikoImage,omitempty"`
	HelperImage         string `json:"helperImage,omitempty"`
	BuildCluster        string `json:"buildCluster,omitempty"`
	BuildNamespace      string `json:"buildNamespace,omitempty"`
	BuildServiceAccount string `json:"buildServiceAccount,omitempty"`
	CustomDockerfile    string `json:"customDockerfile,omitempty"`
	ContextServerURL    string `json:"contextServerURL,omitempty"`
}

// DeployOptions controls creating or updating a Kubernetes Deployment and optional Service.
type DeployOptions struct {
	Cluster             string   `json:"cluster"`
	Namespace           string   `json:"namespace"`
	AppName             string   `json:"appName"`
	Replicas            int32    `json:"replicas"`
	ContainerPort       int32    `json:"containerPort"`
	ImagePullPolicy     string   `json:"imagePullPolicy,omitempty"`
	ImagePullSecretName string   `json:"imagePullSecretName,omitempty"`
	CreatePullSecret    bool     `json:"createPullSecret"`
	Env                 []EnvVar `json:"env,omitempty"`
	CPURequest          string   `json:"cpuRequest,omitempty"`
	CPULimit            string   `json:"cpuLimit,omitempty"`
	MemoryRequest       string   `json:"memoryRequest,omitempty"`
	MemoryLimit         string   `json:"memoryLimit,omitempty"`
	CreateService       bool     `json:"createService"`
	ServiceType         string   `json:"serviceType,omitempty"` // ClusterIP or NodePort
	ServicePort         int32    `json:"servicePort,omitempty"`
	NodePort            int32    `json:"nodePort,omitempty"`
}

// TaskRequest is the JSON metadata part submitted alongside the uploaded artifact file.
type TaskRequest struct {
	Engine           string        `json:"engine"`       // "oci" or "kaniko"
	Mode             string        `json:"mode"`         // "build-only" or "build-and-deploy"
	ArtifactType     string        `json:"artifactType"` // "jar", "frontend", "custom"
	SourceRegistryID string        `json:"sourceRegistryId,omitempty"`
	TargetRegistryID string        `json:"targetRegistryId"`
	BaseImage        string        `json:"baseImage"`
	TargetRepository string        `json:"targetRepository"` // e.g. "apps/demo-service"
	TargetTag        string        `json:"targetTag"`        // e.g. "v1.0.0"
	Build            BuildOptions  `json:"build"`
	Deploy           DeployOptions `json:"deploy"`
}

// TaskRecord tracks an asynchronous build/deploy execution and its logs.
type TaskRecord struct {
	ID             string     `json:"id"`
	Status         string     `json:"status"`
	Step           string     `json:"step"`
	Engine         string     `json:"engine"`
	Mode           string     `json:"mode"`
	ArtifactType   string     `json:"artifactType"`
	ArtifactName   string     `json:"artifactName"`
	BaseImage      string     `json:"baseImage"`
	TargetImage    string     `json:"targetImage"`
	ImageDigest    string     `json:"imageDigest,omitempty"`
	Cluster        string     `json:"cluster,omitempty"`
	Namespace      string     `json:"namespace,omitempty"`
	AppName        string     `json:"appName,omitempty"`
	KanikoJobName  string     `json:"kanikoJobName,omitempty"`
	DeploymentName string     `json:"deploymentName,omitempty"`
	ServiceName    string     `json:"serviceName,omitempty"`
	Error          string     `json:"error,omitempty"`
	Logs           []string   `json:"logs"`
	CreatedAt      time.Time  `json:"createdAt"`
	UpdatedAt      time.Time  `json:"updatedAt"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
}

// ProjectListResponse holds top-level projects/namespaces discovered from a registry.
type ProjectListResponse struct {
	Projects []string `json:"projects"`
	Source   string   `json:"source"` // "harbor" or "v2"
}

// RepositoryListResponse holds repositories discovered from a registry.
type RepositoryListResponse struct {
	Repositories []string `json:"repositories"`
	Source       string   `json:"source"` // "harbor" or "v2"
}

// TagListResponse holds tags for a repository.
type TagListResponse struct {
	Repository string   `json:"repository"`
	Tags       []string `json:"tags"`
}

var (
	validK8sNameRe = regexp.MustCompile(`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`)
	validRepoRe    = regexp.MustCompile(`^[a-z0-9]+([._-][a-z0-9]+)*(/[a-z0-9]+([._-][a-z0-9]+)*)*$`)
	validTagRe     = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)
)

// NormalizeImageRef strips an accidental leading "docker pull " prefix pasted from Harbor UI.
func NormalizeImageRef(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) >= len("docker pull ") && strings.EqualFold(s[:len("docker pull ")], "docker pull ") {
		s = strings.TrimSpace(s[len("docker pull "):])
	}
	return s
}

// Validate checks a TaskRequest for required fields and safe values.
func (r *TaskRequest) Validate() error {
	r.BaseImage = NormalizeImageRef(r.BaseImage)
	r.Build.KanikoImage = NormalizeImageRef(r.Build.KanikoImage)
	r.Build.HelperImage = NormalizeImageRef(r.Build.HelperImage)

	if r.Engine != EngineOCI && r.Engine != EngineKaniko {
		return fmt.Errorf("unsupported build engine %q", r.Engine)
	}

	if r.Mode != ModeBuildOnly && r.Mode != ModeBuildAndDeploy {
		return fmt.Errorf("unsupported execution mode %q", r.Mode)
	}

	if r.ArtifactType != ArtifactJAR && r.ArtifactType != ArtifactFrontend && r.ArtifactType != ArtifactCustom {
		return fmt.Errorf("unsupported artifact type %q", r.ArtifactType)
	}

	if r.ArtifactType == ArtifactCustom && r.Engine != EngineKaniko {
		return errors.New("custom Dockerfile builds require the Kaniko engine")
	}

	if r.ArtifactType != ArtifactCustom && strings.TrimSpace(r.BaseImage) == "" {
		return errors.New("baseImage is required")
	}

	if strings.TrimSpace(r.TargetRegistryID) == "" {
		return errors.New("targetRegistryId is required")
	}

	repo := strings.Trim(strings.TrimSpace(r.TargetRepository), "/")
	if !validRepoRe.MatchString(repo) {
		return fmt.Errorf("invalid targetRepository %q (use lowercase letters, digits, '.', '_', '-', '/')", r.TargetRepository)
	}

	tag := strings.TrimSpace(r.TargetTag)
	if !validTagRe.MatchString(tag) {
		return fmt.Errorf("invalid targetTag %q", r.TargetTag)
	}

	if r.Engine == EngineKaniko {
		if strings.TrimSpace(r.Build.BuildCluster) == "" {
			return errors.New("build.buildCluster is required for Kaniko builds")
		}
		if r.ArtifactType == ArtifactCustom && strings.TrimSpace(r.Build.CustomDockerfile) == "" {
			return errors.New("build.customDockerfile is required for custom Dockerfile builds")
		}
	}

	if r.Mode == ModeBuildAndDeploy {
		if strings.TrimSpace(r.Deploy.Cluster) == "" {
			return errors.New("deploy.cluster is required when deploying")
		}
		if strings.TrimSpace(r.Deploy.Namespace) == "" {
			return errors.New("deploy.namespace is required when deploying")
		}
		if !validK8sNameRe.MatchString(r.Deploy.AppName) || len(r.Deploy.AppName) > 63 {
			return fmt.Errorf("invalid deploy.appName %q (must be a valid Kubernetes DNS label)", r.Deploy.AppName)
		}
		if r.Deploy.Replicas < 0 || r.Deploy.Replicas > 100 {
			return fmt.Errorf("deploy.replicas must be between 0 and 100")
		}
	}

	return nil
}

// DefaultNginxConfig generates an Nginx server block suitable for static or SPA frontends.
func DefaultNginxConfig(port int32, root string, spaFallback bool) string {
	if port <= 0 {
		port = 80
	}
	if strings.TrimSpace(root) == "" {
		root = "/usr/share/nginx/html"
	}

	locationBlock := "    try_files $uri $uri/ =404;"
	if spaFallback {
		locationBlock = "    try_files $uri $uri/ /index.html;"
	}

	return fmt.Sprintf(`server {
  listen %d;
  server_name _;

  root %s;
  index index.html index.htm;

  location / {
%s
  }
}
`, port, root, locationBlock)
}

// GenerateDockerfile produces a reproducible Dockerfile for Kaniko builds based on TaskRequest.
func GenerateDockerfile(req TaskRequest, artifactFileName string) string {
	if strings.TrimSpace(req.Build.CustomDockerfile) != "" {
		return req.Build.CustomDockerfile
	}

	var b strings.Builder
	fmt.Fprintf(&b, "FROM %s\n", strings.TrimSpace(req.BaseImage))

	for _, env := range req.Build.Env {
		if strings.TrimSpace(env.Name) != "" {
			fmt.Fprintf(&b, "ENV %s=%q\n", strings.TrimSpace(env.Name), env.Value)
		}
	}

	switch req.ArtifactType {
	case ArtifactJAR:
		workDir := strings.TrimSpace(req.Build.WorkDir)
		if workDir == "" {
			workDir = "/app"
		}
		port := req.Build.AppPort
		if port <= 0 {
			port = 8080
		}
		if artifactFileName == "" {
			artifactFileName = "app.jar"
		}

		fmt.Fprintf(&b, "WORKDIR %s\n", workDir)
		fmt.Fprintf(&b, "COPY %s %s/app.jar\n", artifactFileName, strings.TrimRight(workDir, "/"))
		fmt.Fprintf(&b, "EXPOSE %d\n", port)

		entry := buildJavaEntrypoint(strings.TrimRight(workDir, "/")+"/app.jar", req.Build.JavaOpts, req.Build.ExtraArgs)
		quoted := make([]string, len(entry))
		for i, arg := range entry {
			quoted[i] = fmt.Sprintf("%q", arg)
		}
		fmt.Fprintf(&b, "ENTRYPOINT [%s]\n", strings.Join(quoted, ", "))

	case ArtifactFrontend:
		root := strings.TrimSpace(req.Build.NginxRoot)
		if root == "" {
			root = "/usr/share/nginx/html"
		}
		port := req.Build.AppPort
		if port <= 0 {
			port = 80
		}

		fmt.Fprintf(&b, "COPY dist/ %s/\n", strings.TrimRight(root, "/"))
		if req.Build.SPAFallback || strings.TrimSpace(req.Build.CustomNginxConf) != "" {
			b.WriteString("COPY default.conf /etc/nginx/conf.d/default.conf\n")
		}
		fmt.Fprintf(&b, "EXPOSE %d\n", port)
	}

	return b.String()
}

// buildJavaEntrypoint creates an exec-form entrypoint slice that works even on distroless JRE images.
func buildJavaEntrypoint(jarPath, javaOpts, extraArgs string) []string {
	cmd := []string{"java"}
	if opts := strings.Fields(javaOpts); len(opts) > 0 {
		cmd = append(cmd, opts...)
	}
	cmd = append(cmd, "-jar", jarPath)
	if args := strings.Fields(extraArgs); len(args) > 0 {
		cmd = append(cmd, args...)
	}
	return cmd
}
