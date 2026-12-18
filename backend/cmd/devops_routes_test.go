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
	"github.com/kubernetes-sigs/headlamp/backend/pkg/devops"
	"github.com/kubernetes-sigs/headlamp/backend/pkg/headlampconfig"
	"github.com/stretchr/testify/require"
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
	require.NotEmpty(t, view.DefaultKanikoImage)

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
