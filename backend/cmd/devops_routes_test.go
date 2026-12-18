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
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gorilla/mux"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/auth"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/devops"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/headlampconfig"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/kubeconfig"
	"github.com/stretchr/testify/require"
	"k8s.io/client-go/tools/clientcmd/api"
)

func TestDevOpsRoutes_ConfigAndRegistryCRUD(t *testing.T) {
	cfg := &HeadlampConfig{
		HeadlampConfig: &headlampconfig.HeadlampConfig{
			HeadlampCFG: &headlampconfig.HeadlampCFG{
				DevOpsDataDir: t.TempDir(),
			},
		},
	}

	router := mux.NewRouter()
	cfg.addDevOpsRoutes(router)

	// GET /devops/config
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/devops/config", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var view devops.DevOpsConfigView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &view))
	require.Empty(t, view.Registries)
	require.Empty(t, view.DefaultKanikoImage)
	require.Empty(t, view.DefaultHelperImage)

	// PUT /devops/settings
	settingsBody, err := json.Marshal(devops.DevOpsSettings{
		DefaultKanikoImage:         "10.0.0.10:5000/cicd/executor:v1.23.2",
		DefaultHelperImage:         "",
		DefaultBuildNamespace:      "cicd",
		DefaultBuildServiceAccount: "kaniko-builder",
		ContextServerURL:           "http://headlamp.kube-system.svc:80",
	})
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPut, "/devops/settings", bytes.NewReader(settingsBody))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var updatedView devops.DevOpsConfigView
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &updatedView))
	require.Equal(t, "10.0.0.10:5000/cicd/executor:v1.23.2", updatedView.DefaultKanikoImage)
	require.Empty(t, updatedView.DefaultHelperImage)
	require.Equal(t, "cicd", updatedView.DefaultBuildNamespace)
	require.Equal(t, "kaniko-builder", updatedView.DefaultBuildServiceAccount)
	require.Equal(t, "http://headlamp.kube-system.svc:80", updatedView.ContextServerURL)

	// POST /devops/registries
	body, err := json.Marshal(devops.RegistryConfig{
		Name:      "Harbor Internal",
		URL:       "http://10.0.0.10:5000",
		Type:      devops.RegistryTypeHarbor,
		Username:  "admin",
		Password:  "secret-pass",
		PlainHTTP: true,
	})
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/devops/registries", bytes.NewReader(body))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	var created devops.RegistryConfig
	require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &created))
	require.NotEmpty(t, created.ID)
	require.True(t, created.HasPassword)
	require.Empty(t, created.Password)

	// POST /devops/base-images
	imgBody, err := json.Marshal(devops.BaseImagePreset{
		Name:         "Temurin 17",
		Image:        "10.0.0.10:5000/library/temurin:17-jre",
		ArtifactType: devops.ArtifactJAR,
		DefaultPort:  8080,
	})
	require.NoError(t, err)

	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, "/devops/base-images", bytes.NewReader(imgBody))
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// GET /devops/tasks
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodGet, "/devops/tasks", nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)

	// DELETE /devops/registries/{id}
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodDelete, "/devops/registries/"+created.ID, nil)
	router.ServeHTTP(rec, req)
	require.Equal(t, http.StatusOK, rec.Code)
}

func TestDevOpsRoutes_ClusterScopedCookieAuth(t *testing.T) {
	store := kubeconfig.NewContextStore()
	require.NoError(t, store.AddContext(&kubeconfig.Context{
		Name:   "main",
		Source: kubeconfig.InCluster,
		Cluster: &api.Cluster{
			Server: "https://127.0.0.1:6443",
		},
		AuthInfo:    &api.AuthInfo{},
		KubeContext: &api.Context{Cluster: "main", AuthInfo: "main"},
	}))

	cfg := &HeadlampConfig{
		HeadlampConfig: &headlampconfig.HeadlampConfig{
			HeadlampCFG: &headlampconfig.HeadlampCFG{
				UseInCluster:    true,
				KubeConfigStore: store,
				DevOpsDataDir:   t.TempDir(),
			},
		},
	}

	router := mux.NewRouter()
	cfg.addDevOpsRoutes(router)
	cfg.handleClusterRequests(router)

	// Generate an auth cookie the same way Headlamp does for in-cluster login.
	cookieRec := httptest.NewRecorder()
	cookieReq := httptest.NewRequest(http.MethodPost, "/clusters/main/set-token", nil)
	require.NoError(t, auth.SetTokenCookie(cookieRec, cookieReq, "main", "my-sa-token", "", 3600))
	cookies := cookieRec.Result().Cookies()
	require.NotEmpty(t, cookies)
	require.Equal(t, "/clusters/main", cookies[0].Path)

	// Verify devopsClusterClient extracts the cookie token on /clusters/main/devops/tasks.
	taskReq := httptest.NewRequest(http.MethodPost, "/clusters/main/devops/tasks", nil)
	for _, ck := range cookies {
		taskReq.AddCookie(ck)
	}
	_, restCfg, err := cfg.devopsClusterClient(taskReq, "main")
	require.NoError(t, err)
	require.Equal(t, "my-sa-token", restCfg.BearerToken)

	// Verify /clusters/main/devops/tasks matches the DevOps handler before the cluster API catch-all.
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, taskReq)
	require.Equal(t, http.StatusBadRequest, rec.Code)
	require.Contains(t, rec.Body.String(), "解析上传表单失败")
}
