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
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"

	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
)

const (
	registryRequestTimeout = 30 * time.Second
	maxCatalogItems        = 200
	maxTagItems            = 100
)

func buildHTTPClient(reg RegistryConfig, timeout time.Duration) (*http.Client, error) {
	tlsCfg := &tls.Config{
		MinVersion:         tls.VersionTLS12,
		InsecureSkipVerify: reg.InsecureSkipTLS, //nolint:gosec // explicitly configured by operator/user for private air-gapped registries
	}

	if strings.TrimSpace(reg.CACertPEM) != "" {
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM([]byte(reg.CACertPEM)) {
			return nil, errors.New("invalid registry CA certificate PEM")
		}
		tlsCfg.RootCAs = pool
	}

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = tlsCfg

	return &http.Client{
		Transport: transport,
		Timeout:   timeout,
	}, nil
}

func newOrasAuthClient(reg RegistryConfig, timeout time.Duration) (*auth.Client, error) {
	httpClient, err := buildHTTPClient(reg, timeout)
	if err != nil {
		return nil, err
	}

	host, err := reg.Host()
	if err != nil {
		return nil, err
	}

	client := &auth.Client{
		Client: httpClient,
		Cache:  auth.NewCache(),
	}

	if reg.Username != "" || reg.Password != "" {
		client.Credential = auth.StaticCredential(host, auth.Credential{
			Username: reg.Username,
			Password: reg.Password,
		})
	}

	return client, nil
}

func newRemoteRegistry(reg RegistryConfig, timeout time.Duration) (*remote.Registry, error) {
	host, err := reg.Host()
	if err != nil {
		return nil, err
	}

	r, err := remote.NewRegistry(host)
	if err != nil {
		return nil, err
	}

	authClient, err := newOrasAuthClient(reg, timeout)
	if err != nil {
		return nil, err
	}

	r.Client = authClient
	r.PlainHTTP = reg.Scheme() == "http"
	return r, nil
}

func newRemoteRepository(reg RegistryConfig, repoName string, timeout time.Duration) (*remote.Repository, error) {
	host, err := reg.Host()
	if err != nil {
		return nil, err
	}

	repoName = strings.Trim(strings.TrimSpace(repoName), "/")
	repo, err := remote.NewRepository(host + "/" + repoName)
	if err != nil {
		return nil, err
	}

	authClient, err := newOrasAuthClient(reg, timeout)
	if err != nil {
		return nil, err
	}

	repo.Client = authClient
	repo.PlainHTTP = reg.Scheme() == "http"
	return repo, nil
}

// TestRegistryConnection checks whether the registry is reachable and credentials are accepted.
func TestRegistryConnection(ctx context.Context, reg RegistryConfig) error {
	r, err := newRemoteRegistry(reg, registryRequestTimeout)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, registryRequestTimeout)
	defer cancel()

	return r.Ping(ctx)
}

// ListProjects discovers Harbor projects (via Harbor v2 API) or top-level
// repository namespaces (via Registry v2 _catalog fallback).
func ListProjects(ctx context.Context, reg RegistryConfig) (*ProjectListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, registryRequestTimeout)
	defer cancel()

	if reg.Type == RegistryTypeHarbor {
		projects, err := listHarborProjects(ctx, reg)
		if err == nil {
			sort.Strings(projects)
			return &ProjectListResponse{
				Projects: projects,
				Source:   RegistryTypeHarbor,
			}, nil
		}
		// Fall back to deriving top-level prefixes from _catalog if Harbor API is unavailable.
	}

	repoResp, err := ListRepositories(ctx, reg, "")
	if err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	projects := make([]string, 0)
	for _, repo := range repoResp.Repositories {
		if slash := strings.IndexByte(repo, '/'); slash > 0 {
			p := repo[:slash]
			if !seen[p] {
				seen[p] = true
				projects = append(projects, p)
			}
		}
	}
	sort.Strings(projects)

	return &ProjectListResponse{
		Projects: projects,
		Source:   RegistryTypeStandard,
	}, nil
}

func listHarborProjects(ctx context.Context, reg RegistryConfig) ([]string, error) {
	host, err := reg.Host()
	if err != nil {
		return nil, err
	}

	httpClient, err := buildHTTPClient(reg, registryRequestTimeout)
	if err != nil {
		return nil, err
	}

	endpoint := fmt.Sprintf("%s://%s/api/v2.0/projects?page=1&page_size=100", reg.Scheme(), host)
	var projects []harborProject
	if err := harborGetJSON(ctx, httpClient, reg, endpoint, &projects); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(projects))
	for _, p := range projects {
		if strings.TrimSpace(p.Name) != "" {
			names = append(names, strings.TrimSpace(p.Name))
		}
	}
	return names, nil
}

// ListRepositories discovers repositories in Harbor (via Harbor v2 API) or Docker Registry v2 (_catalog).
func ListRepositories(ctx context.Context, reg RegistryConfig, query string) (*RepositoryListResponse, error) {
	ctx, cancel := context.WithTimeout(ctx, registryRequestTimeout)
	defer cancel()

	queryLower := strings.ToLower(strings.TrimSpace(query))

	if reg.Type == RegistryTypeHarbor {
		repos, err := listHarborRepositories(ctx, reg, queryLower)
		if err == nil {
			sort.Strings(repos)
			return &RepositoryListResponse{
				Repositories: repos,
				Source:       RegistryTypeHarbor,
			}, nil
		}
		// Fall back to standard Registry v2 _catalog if Harbor API is unavailable.
	}

	r, err := newRemoteRegistry(reg, registryRequestTimeout)
	if err != nil {
		return nil, err
	}
	r.RepositoryListPageSize = 100

	var repos []string
	err = r.Repositories(ctx, "", func(batch []string) error {
		for _, name := range batch {
			if queryLower == "" || strings.Contains(strings.ToLower(name), queryLower) {
				repos = append(repos, name)
				if len(repos) >= maxCatalogItems {
					return io.EOF
				}
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("listing registry repositories: %w", err)
	}

	sort.Strings(repos)
	return &RepositoryListResponse{
		Repositories: repos,
		Source:       RegistryTypeStandard,
	}, nil
}

type harborProject struct {
	Name string `json:"name"`
}

type harborRepository struct {
	Name string `json:"name"`
}

func listHarborRepositories(ctx context.Context, reg RegistryConfig, queryLower string) ([]string, error) {
	host, err := reg.Host()
	if err != nil {
		return nil, err
	}

	httpClient, err := buildHTTPClient(reg, registryRequestTimeout)
	if err != nil {
		return nil, err
	}

	baseURL := fmt.Sprintf("%s://%s/api/v2.0", reg.Scheme(), host)
	projectsURL := baseURL + "/projects?page=1&page_size=50"

	var projects []harborProject
	if err := harborGetJSON(ctx, httpClient, reg, projectsURL, &projects); err != nil {
		return nil, err
	}

	repos := make([]string, 0)
	for _, p := range projects {
		if p.Name == "" {
			continue
		}
		repoURL := fmt.Sprintf("%s/projects/%s/repositories?page=1&page_size=100", baseURL, url.PathEscape(p.Name))
		if queryLower != "" {
			repoURL += "&q=" + url.QueryEscape("name=~"+queryLower)
		}

		var projectRepos []harborRepository
		if err := harborGetJSON(ctx, httpClient, reg, repoURL, &projectRepos); err != nil {
			continue
		}

		for _, repo := range projectRepos {
			if queryLower == "" || strings.Contains(strings.ToLower(repo.Name), queryLower) {
				repos = append(repos, repo.Name)
				if len(repos) >= maxCatalogItems {
					return repos, nil
				}
			}
		}
	}

	return repos, nil
}

func harborGetJSON(ctx context.Context, client *http.Client, reg RegistryConfig, endpoint string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if reg.Username != "" || reg.Password != "" {
		req.SetBasicAuth(reg.Username, reg.Password)
	}

	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("harbor API returned HTTP %d", resp.StatusCode)
	}

	return json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(out)
}

// ListTags returns tags for a repository from the configured registry.
func ListTags(ctx context.Context, reg RegistryConfig, repoName string) (*TagListResponse, error) {
	repoName = strings.Trim(strings.TrimSpace(repoName), "/")
	if repoName == "" {
		return nil, errors.New("repository name is required")
	}

	ctx, cancel := context.WithTimeout(ctx, registryRequestTimeout)
	defer cancel()

	repo, err := newRemoteRepository(reg, repoName, registryRequestTimeout)
	if err != nil {
		return nil, err
	}
	repo.TagListPageSize = 100

	var tags []string
	err = repo.Tags(ctx, "", func(batch []string) error {
		for _, t := range batch {
			tags = append(tags, t)
			if len(tags) >= maxTagItems {
				return io.EOF
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, fmt.Errorf("listing tags for %q: %w", repoName, err)
	}

	// Show newest-looking / reverse-lexicographical tags first for convenience.
	sort.Slice(tags, func(i, j int) bool {
		return tags[i] > tags[j]
	})

	return &TagListResponse{
		Repository: repoName,
		Tags:       tags,
	}, nil
}
