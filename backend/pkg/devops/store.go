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
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

const (
	maxStoredTasks = 100
	maxLogsPerTask = 2000
)

type persistedState struct {
	Registries  []RegistryConfig  `json:"registries"`
	BaseImages  []BaseImagePreset `json:"baseImages"`
	Settings    DevOpsSettings    `json:"settings,omitempty"`
	HasSettings bool              `json:"hasSettings,omitempty"`
}

// ServiceOptions configures operator-supplied defaults for NewServiceWithOptions.
type ServiceOptions struct {
	PresetFile         string
	DataDir            string
	ContextServerURL   string
	DefaultKanikoImage string
	DefaultHelperImage string
}

// ContextBlob is a short-lived build context archive served to a Kaniko Job initContainer.
type ContextBlob struct {
	FilePath  string
	ExpiresAt time.Time
}

// Service manages DevOps registries, base image presets, build/deploy tasks, and one-time contexts.
type Service struct {
	mu sync.RWMutex

	preset   PresetConfig
	dataDir  string
	userData persistedState

	tasks        map[string]*TaskRecord
	taskOrder    []string
	lastTaskSave time.Time

	contexts map[string]ContextBlob
}

// NewService initializes a DevOps service with optional operator preset file and user persistence dir.
func NewService(presetFile, dataDir, contextServerURL string) (*Service, error) {
	return NewServiceWithOptions(ServiceOptions{
		PresetFile:       presetFile,
		DataDir:          dataDir,
		ContextServerURL: contextServerURL,
	})
}

// NewServiceWithOptions initializes a DevOps service with operator preset file, CLI defaults, and persistence dir.
func NewServiceWithOptions(opts ServiceOptions) (*Service, error) {
	s := &Service{
		dataDir:  opts.DataDir,
		tasks:    make(map[string]*TaskRecord),
		contexts: make(map[string]ContextBlob),
	}

	if strings.TrimSpace(opts.PresetFile) != "" {
		raw, err := os.ReadFile(opts.PresetFile) //nolint:gosec // preset path comes from operator CLI flag
		if err != nil {
			return nil, fmt.Errorf("reading devops preset config %q: %w", opts.PresetFile, err)
		}

		if err := json.Unmarshal(raw, &s.preset); err != nil {
			return nil, fmt.Errorf("parsing devops preset config %q: %w", opts.PresetFile, err)
		}

		for i := range s.preset.Registries {
			s.preset.Registries[i].ReadOnly = true
			if s.preset.Registries[i].ID == "" {
				s.preset.Registries[i].ID = fmt.Sprintf("preset-reg-%d", i+1)
			}
			if s.preset.Registries[i].Type == "" {
				s.preset.Registries[i].Type = RegistryTypeHarbor
			}
		}

		for i := range s.preset.BaseImages {
			s.preset.BaseImages[i].ReadOnly = true
			if s.preset.BaseImages[i].ID == "" {
				s.preset.BaseImages[i].ID = fmt.Sprintf("preset-img-%d", i+1)
			}
			if s.preset.BaseImages[i].ArtifactType == "" {
				s.preset.BaseImages[i].ArtifactType = "any"
			}
		}
	}

	if kaniko := NormalizeImageRef(opts.DefaultKanikoImage); kaniko != "" {
		s.preset.DefaultKanikoImage = kaniko
	} else {
		s.preset.DefaultKanikoImage = NormalizeImageRef(s.preset.DefaultKanikoImage)
	}
	if helper := NormalizeImageRef(opts.DefaultHelperImage); helper != "" {
		s.preset.DefaultHelperImage = helper
	} else {
		s.preset.DefaultHelperImage = NormalizeImageRef(s.preset.DefaultHelperImage)
	}
	if s.preset.DefaultBuildNamespace == "" {
		s.preset.DefaultBuildNamespace = DefaultBuildNamespace
	}
	if s.preset.MaxUploadMB <= 0 {
		s.preset.MaxUploadMB = DefaultMaxUploadMB
	}
	if strings.TrimSpace(opts.ContextServerURL) != "" {
		s.preset.ContextServerURL = strings.TrimRight(strings.TrimSpace(opts.ContextServerURL), "/")
	}

	if s.dataDir != "" {
		if err := s.loadUserData(); err != nil {
			return nil, err
		}
		if err := s.loadTasks(); err != nil {
			return nil, err
		}
	}

	return s, nil
}

func (s *Service) stateFilePath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "devops-state.json")
}

func (s *Service) tasksFilePath() string {
	if s.dataDir == "" {
		return ""
	}
	return filepath.Join(s.dataDir, "devops-tasks.json")
}

func (s *Service) loadTasks() error {
	path := s.tasksFilePath()
	if path == "" {
		return nil
	}

	raw, err := os.ReadFile(path) //nolint:gosec // internal persistence path
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading devops tasks: %w", err)
	}

	var stored []*TaskRecord
	if err := json.Unmarshal(raw, &stored); err != nil {
		return fmt.Errorf("parsing devops tasks: %w", err)
	}

	sort.Slice(stored, func(i, j int) bool {
		return stored[i].CreatedAt.Before(stored[j].CreatedAt)
	})
	if len(stored) > maxStoredTasks {
		stored = stored[len(stored)-maxStoredTasks:]
	}

	now := time.Now().UTC()
	interrupted := false
	for _, t := range stored {
		if t == nil || t.ID == "" {
			continue
		}
		if t.Logs == nil {
			t.Logs = []string{}
		}
		if t.Status == TaskStatusPending || t.Status == TaskStatusRunning {
			t.Status = TaskStatusFailed
			t.Step = "interrupted"
			t.Error = "服务重启，任务已中断"
			t.FinishedAt = &now
			t.UpdatedAt = now
			if len(t.Logs) < maxLogsPerTask {
				t.Logs = append(t.Logs, fmt.Sprintf("[%s] 服务重启，未完成的任务已标记为中断", now.Format("15:04:05")))
			}
			interrupted = true
		}
		s.tasks[t.ID] = t
		s.taskOrder = append(s.taskOrder, t.ID)
	}

	if interrupted {
		_ = s.saveTasksLocked()
	}

	return nil
}

func (s *Service) saveTasksLocked() error {
	path := s.tasksFilePath()
	if path == "" {
		return nil
	}

	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return fmt.Errorf("creating devops data dir: %w", err)
	}

	list := make([]*TaskRecord, 0, len(s.taskOrder))
	for _, id := range s.taskOrder {
		if t, ok := s.tasks[id]; ok {
			list = append(list, cloneTask(t))
		}
	}

	raw, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("writing devops tasks: %w", err)
	}

	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	s.lastTaskSave = time.Now()
	return nil
}

func (s *Service) loadUserData() error {
	path := s.stateFilePath()
	if path == "" {
		return nil
	}

	raw, err := os.ReadFile(path) //nolint:gosec // internal persistence path
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return fmt.Errorf("reading devops state: %w", err)
	}

	var st persistedState
	if err := json.Unmarshal(raw, &st); err != nil {
		return fmt.Errorf("parsing devops state: %w", err)
	}

	s.userData = st
	return nil
}

func (s *Service) saveUserDataLocked() error {
	path := s.stateFilePath()
	if path == "" {
		return nil
	}

	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return fmt.Errorf("creating devops data dir: %w", err)
	}

	raw, err := json.MarshalIndent(s.userData, "", "  ")
	if err != nil {
		return err
	}

	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return fmt.Errorf("writing devops state: %w", err)
	}

	return os.Rename(tmp, path)
}

// ConfigView returns a redacted view of all registries, presets, and defaults.
func (s *Service) ConfigView() DevOpsConfigView {
	s.mu.RLock()
	defer s.mu.RUnlock()

	regs := make([]RegistryConfig, 0, len(s.preset.Registries)+len(s.userData.Registries))
	for _, r := range s.preset.Registries {
		regs = append(regs, r.Redacted())
	}
	for _, r := range s.userData.Registries {
		regs = append(regs, r.Redacted())
	}

	imgs := make([]BaseImagePreset, 0, len(s.preset.BaseImages)+len(s.userData.BaseImages))
	imgs = append(imgs, s.preset.BaseImages...)
	imgs = append(imgs, s.userData.BaseImages...)

	defaultKanikoImage := s.preset.DefaultKanikoImage
	defaultHelperImage := s.preset.DefaultHelperImage
	defaultBuildNamespace := s.preset.DefaultBuildNamespace
	defaultBuildServiceAccount := s.preset.DefaultBuildServiceAccount
	contextServerURL := s.preset.ContextServerURL

	if s.userData.HasSettings {
		if s.userData.Settings.DefaultKanikoImage != "" {
			defaultKanikoImage = s.userData.Settings.DefaultKanikoImage
		}
		// Helper image may intentionally be saved as empty string (auto-reuse BaseImage).
		defaultHelperImage = s.userData.Settings.DefaultHelperImage
		if s.userData.Settings.DefaultBuildNamespace != "" {
			defaultBuildNamespace = s.userData.Settings.DefaultBuildNamespace
		}
		defaultBuildServiceAccount = s.userData.Settings.DefaultBuildServiceAccount
		if s.userData.Settings.ContextServerURL != "" {
			contextServerURL = s.userData.Settings.ContextServerURL
		}
	}

	return DevOpsConfigView{
		Registries:                 regs,
		BaseImages:                 imgs,
		DefaultKanikoImage:         defaultKanikoImage,
		DefaultHelperImage:         defaultHelperImage,
		DefaultBuildNamespace:      defaultBuildNamespace,
		DefaultBuildServiceAccount: defaultBuildServiceAccount,
		ContextServerURL:           contextServerURL,
		MaxUploadMB:                s.preset.MaxUploadMB,
	}
}

// UpdateSettings persists user-configured Kaniko build defaults into devops-state.json.
func (s *Service) UpdateSettings(settings DevOpsSettings) (DevOpsConfigView, error) {
	cleaned := DevOpsSettings{
		DefaultKanikoImage:         NormalizeImageRef(settings.DefaultKanikoImage),
		DefaultHelperImage:         NormalizeImageRef(settings.DefaultHelperImage),
		DefaultBuildNamespace:      strings.TrimSpace(settings.DefaultBuildNamespace),
		DefaultBuildServiceAccount: strings.TrimSpace(settings.DefaultBuildServiceAccount),
		ContextServerURL:           strings.TrimRight(strings.TrimSpace(settings.ContextServerURL), "/"),
	}

	s.mu.Lock()
	s.userData.Settings = cleaned
	s.userData.HasSettings = true
	err := s.saveUserDataLocked()
	s.mu.Unlock()
	if err != nil {
		return DevOpsConfigView{}, err
	}

	return s.ConfigView(), nil
}

// MaxUploadBytes returns the configured artifact upload size cap in bytes.
func (s *Service) MaxUploadBytes() int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.preset.MaxUploadMB * 1024 * 1024
}

// GetRegistry returns the full RegistryConfig (including password) by ID.
func (s *Service) GetRegistry(id string) (RegistryConfig, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, r := range s.preset.Registries {
		if r.ID == id {
			return r, true
		}
	}
	for _, r := range s.userData.Registries {
		if r.ID == id {
			return r, true
		}
	}

	return RegistryConfig{}, false
}

// FindRegistryByImageHost matches an image reference's registry host to a configured RegistryConfig.
func (s *Service) FindRegistryByImageHost(imageRef string) (RegistryConfig, bool) {
	host := extractImageHost(imageRef)
	if host == "" {
		return RegistryConfig{}, false
	}

	s.mu.RLock()
	defer s.mu.RUnlock()

	for _, r := range s.preset.Registries {
		if h, err := r.Host(); err == nil && strings.EqualFold(h, host) {
			return r, true
		}
	}
	for _, r := range s.userData.Registries {
		if h, err := r.Host(); err == nil && strings.EqualFold(h, host) {
			return r, true
		}
	}

	return RegistryConfig{}, false
}

// UpsertRegistry creates or updates a user-managed registry entry.
func (s *Service) UpsertRegistry(reg RegistryConfig) (RegistryConfig, error) {
	reg.Name = strings.TrimSpace(reg.Name)
	reg.URL = strings.TrimRight(strings.TrimSpace(reg.URL), "/")
	if reg.Name == "" {
		return RegistryConfig{}, errors.New("registry name is required")
	}
	if _, err := reg.Host(); err != nil {
		return RegistryConfig{}, err
	}
	if reg.Type != RegistryTypeHarbor && reg.Type != RegistryTypeStandard {
		reg.Type = RegistryTypeHarbor
	}
	reg.ReadOnly = false

	s.mu.Lock()
	defer s.mu.Unlock()

	if reg.ID != "" {
		for _, preset := range s.preset.Registries {
			if preset.ID == reg.ID {
				return RegistryConfig{}, errors.New("cannot modify operator preset registry")
			}
		}

		for i, existing := range s.userData.Registries {
			if existing.ID == reg.ID {
				// Preserve existing password if caller left it empty during an edit.
				if reg.Password == "" && reg.HasPassword {
					reg.Password = existing.Password
				}
				s.userData.Registries[i] = reg
				if err := s.saveUserDataLocked(); err != nil {
					return RegistryConfig{}, err
				}
				return reg.Redacted(), nil
			}
		}
	}

	reg.ID = "reg-" + uuid.NewString()[:8]
	s.userData.Registries = append(s.userData.Registries, reg)
	if err := s.saveUserDataLocked(); err != nil {
		return RegistryConfig{}, err
	}

	return reg.Redacted(), nil
}

// DeleteRegistry removes a user-managed registry by ID.
func (s *Service) DeleteRegistry(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, preset := range s.preset.Registries {
		if preset.ID == id {
			return errors.New("cannot delete operator preset registry")
		}
	}

	for i, existing := range s.userData.Registries {
		if existing.ID == id {
			s.userData.Registries = append(s.userData.Registries[:i], s.userData.Registries[i+1:]...)
			return s.saveUserDataLocked()
		}
	}

	return os.ErrNotExist
}

// AddBaseImage adds a user-managed base image preset.
func (s *Service) AddBaseImage(img BaseImagePreset) (BaseImagePreset, error) {
	img.Name = strings.TrimSpace(img.Name)
	img.Image = strings.TrimSpace(img.Image)
	if img.Name == "" {
		return BaseImagePreset{}, errors.New("base image name is required")
	}
	if img.Image == "" {
		return BaseImagePreset{}, errors.New("base image reference is required")
	}
	if img.ArtifactType != ArtifactJAR && img.ArtifactType != ArtifactFrontend && img.ArtifactType != "any" {
		img.ArtifactType = "any"
	}
	img.ReadOnly = false
	img.ID = "img-" + uuid.NewString()[:8]

	s.mu.Lock()
	defer s.mu.Unlock()

	s.userData.BaseImages = append(s.userData.BaseImages, img)
	if err := s.saveUserDataLocked(); err != nil {
		return BaseImagePreset{}, err
	}

	return img, nil
}

// DeleteBaseImage removes a user-managed base image preset by ID.
func (s *Service) DeleteBaseImage(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, preset := range s.preset.BaseImages {
		if preset.ID == id {
			return errors.New("cannot delete operator preset base image")
		}
	}

	for i, existing := range s.userData.BaseImages {
		if existing.ID == id {
			s.userData.BaseImages = append(s.userData.BaseImages[:i], s.userData.BaseImages[i+1:]...)
			return s.saveUserDataLocked()
		}
	}

	return os.ErrNotExist
}

// CreateTask creates and records a new pending task.
func (s *Service) CreateTask(req TaskRequest, artifactName, targetImage string) *TaskRecord {
	now := time.Now().UTC()
	rec := &TaskRecord{
		ID:           "task-" + uuid.NewString()[:8],
		Status:       TaskStatusPending,
		Step:         "queued",
		Engine:       req.Engine,
		Mode:         req.Mode,
		ArtifactType: req.ArtifactType,
		ArtifactName: artifactName,
		BaseImage:    req.BaseImage,
		TargetImage:  targetImage,
		Cluster:      req.Deploy.Cluster,
		Namespace:    req.Deploy.Namespace,
		AppName:      req.Deploy.AppName,
		Logs:         []string{},
		CreatedAt:    now,
		UpdatedAt:    now,
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	s.tasks[rec.ID] = rec
	s.taskOrder = append(s.taskOrder, rec.ID)
	for len(s.taskOrder) > maxStoredTasks {
		oldest := s.taskOrder[0]
		s.taskOrder = s.taskOrder[1:]
		delete(s.tasks, oldest)
	}
	_ = s.saveTasksLocked()

	return cloneTask(rec)
}

// AppendLog appends a timestamped log line to a task.
func (s *Service) AppendLog(taskID, format string, args ...any) {
	line := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), fmt.Sprintf(format, args...))

	s.mu.Lock()
	defer s.mu.Unlock()

	t, ok := s.tasks[taskID]
	if !ok {
		return
	}
	if len(t.Logs) < maxLogsPerTask {
		t.Logs = append(t.Logs, line)
	}
	t.UpdatedAt = time.Now().UTC()
	if time.Since(s.lastTaskSave) >= time.Second {
		_ = s.saveTasksLocked()
	}
}

// UpdateTask applies an atomic update to a task record.
func (s *Service) UpdateTask(taskID string, fn func(t *TaskRecord)) {
	s.mu.Lock()
	defer s.mu.Unlock()

	t, ok := s.tasks[taskID]
	if !ok {
		return
	}
	fn(t)
	t.UpdatedAt = time.Now().UTC()
	_ = s.saveTasksLocked()
}

// GetTask returns a snapshot of a single task.
func (s *Service) GetTask(taskID string) (*TaskRecord, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	t, ok := s.tasks[taskID]
	if !ok {
		return nil, false
	}
	return cloneTask(t), true
}

// ListTasks returns all tasks ordered newest first.
func (s *Service) ListTasks() []*TaskRecord {
	s.mu.RLock()
	defer s.mu.RUnlock()

	out := make([]*TaskRecord, 0, len(s.tasks))
	for _, t := range s.tasks {
		out = append(out, cloneTask(t))
	}
	sort.Slice(out, func(i, j int) bool {
		return out[i].CreatedAt.After(out[j].CreatedAt)
	})
	return out
}

func cloneTask(t *TaskRecord) *TaskRecord {
	cp := *t
	cp.Logs = make([]string, len(t.Logs))
	copy(cp.Logs, t.Logs)
	if t.FinishedAt != nil {
		ft := *t.FinishedAt
		cp.FinishedAt = &ft
	}
	return &cp
}

// RegisterContext registers a temporary file under a random 256-bit token for Kaniko Job fetch.
func (s *Service) RegisterContext(filePath string, ttl time.Duration) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	token := hex.EncodeToString(buf)

	s.mu.Lock()
	defer s.mu.Unlock()
	s.contexts[token] = ContextBlob{
		FilePath:  filePath,
		ExpiresAt: time.Now().Add(ttl),
	}
	return token, nil
}

// ResolveContext looks up a non-expired Kaniko build context archive by token.
func (s *Service) ResolveContext(token string) (string, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()

	blob, ok := s.contexts[token]
	if !ok || time.Now().After(blob.ExpiresAt) {
		return "", false
	}
	return blob.FilePath, true
}

// RevokeContext removes a Kaniko context token and its backing file.
func (s *Service) RevokeContext(token string) {
	s.mu.Lock()
	blob, ok := s.contexts[token]
	delete(s.contexts, token)
	s.mu.Unlock()

	if ok && blob.FilePath != "" {
		_ = os.Remove(blob.FilePath)
	}
}

// extractImageHost returns the registry host part of an image ref if explicitly present.
func extractImageHost(ref string) string {
	ref = strings.TrimSpace(ref)
	slash := strings.IndexByte(ref, '/')
	if slash <= 0 {
		return ""
	}
	first := ref[:slash]
	if strings.Contains(first, ".") || strings.Contains(first, ":") || first == "localhost" {
		return first
	}
	return ""
}
