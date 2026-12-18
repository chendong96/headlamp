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
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go"
	ocispecv1 "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote"
)

const (
	dockerManifestMediaType     = "application/vnd.docker.distribution.manifest.v2+json"
	dockerManifestListMediaType = "application/vnd.docker.distribution.manifest.list.v2+json"
	dockerConfigMediaType       = "application/vnd.docker.container.image.v1+json"
	dockerLayerGzipMediaType    = "application/vnd.docker.image.rootfs.diff.tar.gzip"
	ociLayerGzipMediaType       = ocispecv1.MediaTypeImageLayerGzip

	ociBuildTimeout         = 15 * time.Minute
	maxExtractedArchiveSize = 1 << 30 // 1 GiB uncompressed archive guard
	maxArchiveEntries       = 50000
)

type ociBuildResult struct {
	TargetImage string
	Digest      string
}

type builtLayer struct {
	filePath   string
	diffID     digest.Digest
	compressed digest.Digest
	size       int64
}

func (l *builtLayer) cleanup() {
	if l != nil && l.filePath != "" {
		_ = os.Remove(l.filePath)
	}
}

// BuildAndPushOCI builds a new container image by appending an application layer
// directly onto a base image from the source registry and pushing the result to
// the target registry using OCI Distribution APIs (no Docker daemon required).
func BuildAndPushOCI(
	ctx context.Context,
	sourceReg RegistryConfig,
	targetReg RegistryConfig,
	req TaskRequest,
	artifactPath string,
	logf func(format string, args ...any),
) (*ociBuildResult, error) {
	ctx, cancel := context.WithTimeout(ctx, ociBuildTimeout)
	defer cancel()

	srcHost, srcRepoName, srcRef, err := parseImageReference(req.BaseImage, sourceReg)
	if err != nil {
		return nil, fmt.Errorf("parsing base image %q: %w", req.BaseImage, err)
	}

	targetHost, err := targetReg.Host()
	if err != nil {
		return nil, fmt.Errorf("invalid target registry: %w", err)
	}
	targetRepoName := strings.Trim(strings.TrimSpace(req.TargetRepository), "/")
	targetTag := strings.TrimSpace(req.TargetTag)
	fullTargetImage := fmt.Sprintf("%s/%s:%s", targetHost, targetRepoName, targetTag)

	logf("OCI 引擎启动：基础镜像 %s/%s:%s -> 目标镜像 %s", srcHost, srcRepoName, srcRef, fullTargetImage)

	srcRepo, err := newRemoteRepository(sourceReg, srcRepoName, ociBuildTimeout)
	if err != nil {
		return nil, fmt.Errorf("connecting to source registry: %w", err)
	}

	// 1. Fetch base manifest (resolving multi-arch index if needed).
	logf("正在从镜像仓库读取基础镜像清单...")
	targetArch := strings.TrimSpace(req.Build.TargetArch)
	if targetArch == "" {
		targetArch = "amd64"
	}

	manifestDesc, manifest, err := fetchImageManifest(ctx, srcRepo, srcRef, targetArch)
	if err != nil {
		return nil, fmt.Errorf("fetching base image manifest: %w", err)
	}
	logf("已解析基础镜像清单：%s（媒体类型：%s，已有 %d 层）", manifestDesc.Digest, manifestDesc.MediaType, len(manifest.Layers))

	// 2. Fetch base image config.
	cfgRC, err := srcRepo.Blobs().Fetch(ctx, manifest.Config)
	if err != nil {
		return nil, fmt.Errorf("fetching base image config: %w", err)
	}
	cfgBytes, err := io.ReadAll(io.LimitReader(cfgRC, 4<<20))
	_ = cfgRC.Close()
	if err != nil {
		return nil, fmt.Errorf("reading base image config: %w", err)
	}

	var imgCfg ocispecv1.Image
	if err := json.Unmarshal(cfgBytes, &imgCfg); err != nil {
		return nil, fmt.Errorf("parsing base image config: %w", err)
	}

	// 3. Build the new application layer tar.gz.
	logf("正在打包应用镜像层（产物类型：%s）...", req.ArtifactType)
	layer, err := buildArtifactLayer(req, artifactPath, logf)
	if err != nil {
		return nil, fmt.Errorf("building application layer: %w", err)
	}
	defer layer.cleanup()
	logf("应用层打包完成：压缩大小 %.2f MiB，digest=%s", float64(layer.size)/(1024*1024), layer.compressed)

	// 4. Mutate image config (Entrypoint/Cmd/WorkDir/Env/ExposedPorts/RootFS/History).
	mutateImageConfig(&imgCfg, req, layer.diffID)

	newCfgBytes, err := json.Marshal(&imgCfg)
	if err != nil {
		return nil, fmt.Errorf("marshaling updated image config: %w", err)
	}
	newCfgDesc := ocispecv1.Descriptor{
		MediaType: manifest.Config.MediaType,
		Digest:    digest.FromBytes(newCfgBytes),
		Size:      int64(len(newCfgBytes)),
	}
	if newCfgDesc.MediaType == "" {
		newCfgDesc.MediaType = dockerConfigMediaType
	}

	// 5. Connect to target repository and mount/copy base layers.
	targetRepo, err := newRemoteRepository(targetReg, targetRepoName, ociBuildTimeout)
	if err != nil {
		return nil, fmt.Errorf("connecting to target registry: %w", err)
	}

	sameHost := strings.EqualFold(srcHost, targetHost)
	for i, baseLayer := range manifest.Layers {
		exists, err := targetRepo.Blobs().Exists(ctx, baseLayer)
		if err == nil && exists {
			continue
		}

		if sameHost && srcRepoName != targetRepoName {
			logf("正在复用基础层 (%d/%d) %s...", i+1, len(manifest.Layers), shortDigest(baseLayer.Digest))
			err = targetRepo.Mount(ctx, baseLayer, srcRepoName, func() (io.ReadCloser, error) {
				return srcRepo.Blobs().Fetch(ctx, baseLayer)
			})
			if err != nil {
				return nil, fmt.Errorf("mounting base layer %s: %w", baseLayer.Digest, err)
			}
		} else if !sameHost {
			logf("正在跨仓库同步基础层 (%d/%d) %s...", i+1, len(manifest.Layers), shortDigest(baseLayer.Digest))
			rc, err := srcRepo.Blobs().Fetch(ctx, baseLayer)
			if err != nil {
				return nil, fmt.Errorf("fetching base layer %s: %w", baseLayer.Digest, err)
			}
			pushErr := targetRepo.Blobs().Push(ctx, baseLayer, rc)
			_ = rc.Close()
			if pushErr != nil {
				return nil, fmt.Errorf("pushing base layer %s: %w", baseLayer.Digest, pushErr)
			}
		}
	}

	// 6. Push our newly built application layer.
	layerMediaType := ociLayerGzipMediaType
	if manifestDesc.MediaType == dockerManifestMediaType {
		layerMediaType = dockerLayerGzipMediaType
	}
	newLayerDesc := ocispecv1.Descriptor{
		MediaType: layerMediaType,
		Digest:    layer.compressed,
		Size:      layer.size,
	}

	logf("正在推送应用镜像层到 %s/%s...", targetHost, targetRepoName)
	layerFile, err := os.Open(layer.filePath)
	if err != nil {
		return nil, fmt.Errorf("opening layer archive: %w", err)
	}
	pushLayerErr := targetRepo.Blobs().Push(ctx, newLayerDesc, layerFile)
	_ = layerFile.Close()
	if pushLayerErr != nil {
		return nil, fmt.Errorf("pushing application layer: %w", pushLayerErr)
	}

	// 7. Push updated image config blob.
	logf("正在推送镜像配置 (%s)...", shortDigest(newCfgDesc.Digest))
	if err := targetRepo.Blobs().Push(ctx, newCfgDesc, bytes.NewReader(newCfgBytes)); err != nil {
		return nil, fmt.Errorf("pushing image config: %w", err)
	}

	// 8. Build and push updated image manifest.
	manifestMediaType := manifestDesc.MediaType
	if manifestMediaType == "" {
		manifestMediaType = dockerManifestMediaType
	}
	newManifest := ocispecv1.Manifest{
		Versioned: ocispec.Versioned{SchemaVersion: 2},
		MediaType: manifestMediaType,
		Config:    newCfgDesc,
		Layers:    append(append([]ocispecv1.Descriptor(nil), manifest.Layers...), newLayerDesc),
	}
	newManifestBytes, err := json.Marshal(&newManifest)
	if err != nil {
		return nil, fmt.Errorf("marshaling manifest: %w", err)
	}
	newManifestDesc := ocispecv1.Descriptor{
		MediaType: manifestMediaType,
		Digest:    digest.FromBytes(newManifestBytes),
		Size:      int64(len(newManifestBytes)),
	}

	logf("正在推送镜像清单标签 %s...", fullTargetImage)
	if err := targetRepo.Manifests().PushReference(ctx, newManifestDesc, bytes.NewReader(newManifestBytes), targetTag); err != nil {
		return nil, fmt.Errorf("pushing image manifest: %w", err)
	}

	logf("镜像构建并推送成功：%s（%s）", fullTargetImage, newManifestDesc.Digest)
	return &ociBuildResult{
		TargetImage: fullTargetImage,
		Digest:      newManifestDesc.Digest.String(),
	}, nil
}

func fetchImageManifest(
	ctx context.Context,
	repo *remote.Repository,
	reference string,
	targetArch string,
) (ocispecv1.Descriptor, ocispecv1.Manifest, error) {
	desc, rc, err := repo.FetchReference(ctx, reference)
	if err != nil {
		return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, err
	}
	body, err := io.ReadAll(io.LimitReader(rc, 4<<20))
	_ = rc.Close()
	if err != nil {
		return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, err
	}

	// Handle multi-arch OCI Index / Docker Manifest List.
	if desc.MediaType == ocispecv1.MediaTypeImageIndex || desc.MediaType == dockerManifestListMediaType {
		var index ocispecv1.Index
		if err := json.Unmarshal(body, &index); err != nil {
			return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, fmt.Errorf("parsing multi-arch index: %w", err)
		}

		chosen, ok := selectPlatformManifest(index.Manifests, targetArch)
		if !ok {
			return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, fmt.Errorf("no linux/%s manifest found in multi-arch base image", targetArch)
		}

		childRC, err := repo.Manifests().Fetch(ctx, chosen)
		if err != nil {
			return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, fmt.Errorf("fetching platform manifest %s: %w", chosen.Digest, err)
		}
		childBody, err := io.ReadAll(io.LimitReader(childRC, 4<<20))
		_ = childRC.Close()
		if err != nil {
			return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, err
		}

		var manifest ocispecv1.Manifest
		if err := json.Unmarshal(childBody, &manifest); err != nil {
			return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, fmt.Errorf("parsing platform manifest: %w", err)
		}
		if chosen.MediaType == "" {
			chosen.MediaType = manifest.MediaType
		}
		return chosen, manifest, nil
	}

	var manifest ocispecv1.Manifest
	if err := json.Unmarshal(body, &manifest); err != nil {
		return ocispecv1.Descriptor{}, ocispecv1.Manifest{}, fmt.Errorf("parsing base manifest: %w", err)
	}
	if desc.MediaType == "" {
		desc.MediaType = manifest.MediaType
	}
	return desc, manifest, nil
}

func selectPlatformManifest(manifests []ocispecv1.Descriptor, targetArch string) (ocispecv1.Descriptor, bool) {
	var linuxFallback *ocispecv1.Descriptor
	for i := range manifests {
		m := manifests[i]
		if m.Platform == nil {
			continue
		}
		// Skip attestation/unknown entries produced by BuildKit.
		if m.Platform.OS == "unknown" || m.Platform.Architecture == "unknown" {
			continue
		}
		if strings.EqualFold(m.Platform.OS, "linux") {
			if strings.EqualFold(m.Platform.Architecture, targetArch) {
				return m, true
			}
			if linuxFallback == nil {
				cp := m
				linuxFallback = &cp
			}
		}
	}
	if linuxFallback != nil {
		return *linuxFallback, true
	}
	if len(manifests) > 0 {
		return manifests[0], true
	}
	return ocispecv1.Descriptor{}, false
}

func buildArtifactLayer(req TaskRequest, artifactPath string, logf func(string, ...any)) (*builtLayer, error) {
	tmpFile, err := os.CreateTemp("", "headlamp-oci-layer-*.tar.gz")
	if err != nil {
		return nil, err
	}
	tmpPath := tmpFile.Name()

	cleanupOnErr := func(err error) (*builtLayer, error) {
		_ = tmpFile.Close()
		_ = os.Remove(tmpPath)
		return nil, err
	}

	compHash := sha256.New()
	countWriter := &countingWriter{w: io.MultiWriter(tmpFile, compHash)}
	gzWriter := gzip.NewWriter(countWriter)
	uncompHash := sha256.New()
	tarWriter := tar.NewWriter(io.MultiWriter(gzWriter, uncompHash))

	now := time.Now().UTC()

	switch req.ArtifactType {
	case ArtifactJAR:
		workDir := strings.Trim(strings.TrimSpace(req.Build.WorkDir), "/")
		if workDir == "" {
			workDir = "app"
		}
		if err := addTarDir(tarWriter, workDir, now); err != nil {
			return cleanupOnErr(err)
		}
		if err := addFileToTar(tarWriter, artifactPath, path.Join(workDir, "app.jar"), 0o644, now); err != nil {
			return cleanupOnErr(err)
		}

	case ArtifactFrontend:
		nginxRoot := strings.Trim(strings.TrimSpace(req.Build.NginxRoot), "/")
		if nginxRoot == "" {
			nginxRoot = "usr/share/nginx/html"
		}
		fileCount, err := repackFrontendArchive(tarWriter, artifactPath, nginxRoot, now)
		if err != nil {
			return cleanupOnErr(err)
		}
		logf("前端压缩包已解析：写入 %d 个静态文件到 /%s", fileCount, nginxRoot)

		if req.Build.SPAFallback || strings.TrimSpace(req.Build.CustomNginxConf) != "" {
			nginxConf := req.Build.CustomNginxConf
			if strings.TrimSpace(nginxConf) == "" {
				nginxConf = DefaultNginxConfig(req.Build.AppPort, "/"+nginxRoot, req.Build.SPAFallback)
			}
			if err := addTarBytes(tarWriter, "etc/nginx/conf.d/default.conf", []byte(nginxConf), 0o644, now); err != nil {
				return cleanupOnErr(err)
			}
			logf("已注入 Nginx 配置文件 /etc/nginx/conf.d/default.conf")
		}

	default:
		return cleanupOnErr(fmt.Errorf("unsupported OCI artifact type %q", req.ArtifactType))
	}

	if err := tarWriter.Close(); err != nil {
		return cleanupOnErr(err)
	}
	if err := gzWriter.Close(); err != nil {
		return cleanupOnErr(err)
	}
	if err := tmpFile.Close(); err != nil {
		return cleanupOnErr(err)
	}

	return &builtLayer{
		filePath:   tmpPath,
		diffID:     digest.NewDigest(digest.SHA256, uncompHash),
		compressed: digest.NewDigest(digest.SHA256, compHash),
		size:       countWriter.n,
	}, nil
}

func mutateImageConfig(imgCfg *ocispecv1.Image, req TaskRequest, diffID digest.Digest) {
	now := time.Now().UTC()
	imgCfg.Created = &now
	if imgCfg.RootFS.Type == "" {
		imgCfg.RootFS.Type = "layers"
	}
	imgCfg.RootFS.DiffIDs = append(imgCfg.RootFS.DiffIDs, diffID)
	imgCfg.History = append(imgCfg.History, ocispecv1.History{
		Created:   &now,
		CreatedBy: fmt.Sprintf("Headlamp DevOps OCI Builder (%s)", req.ArtifactType),
	})

	if imgCfg.Config.ExposedPorts == nil {
		imgCfg.Config.ExposedPorts = map[string]struct{}{}
	}

	for _, env := range req.Build.Env {
		name := strings.TrimSpace(env.Name)
		if name == "" {
			continue
		}
		imgCfg.Config.Env = upsertEnv(imgCfg.Config.Env, name, env.Value)
	}

	switch req.ArtifactType {
	case ArtifactJAR:
		workDir := strings.TrimSpace(req.Build.WorkDir)
		if workDir == "" {
			workDir = "/app"
		}
		if !strings.HasPrefix(workDir, "/") {
			workDir = "/" + workDir
		}
		port := req.Build.AppPort
		if port <= 0 {
			port = 8080
		}

		imgCfg.Config.WorkingDir = workDir
		imgCfg.Config.ExposedPorts[fmt.Sprintf("%d/tcp", port)] = struct{}{}
		imgCfg.Config.Entrypoint = buildJavaEntrypoint(
			strings.TrimRight(workDir, "/")+"/app.jar",
			req.Build.JavaOpts,
			req.Build.ExtraArgs,
		)
		imgCfg.Config.Cmd = nil

	case ArtifactFrontend:
		port := req.Build.AppPort
		if port <= 0 {
			port = 80
		}
		imgCfg.Config.ExposedPorts[fmt.Sprintf("%d/tcp", port)] = struct{}{}
	}
}

func upsertEnv(existing []string, key, value string) []string {
	prefix := key + "="
	for i, item := range existing {
		if strings.HasPrefix(item, prefix) {
			existing[i] = prefix + value
			return existing
		}
	}
	return append(existing, prefix+value)
}

func parseImageReference(rawRef string, sourceReg RegistryConfig) (host, repoName, ref string, err error) {
	rawRef = strings.TrimSpace(rawRef)
	if rawRef == "" {
		return "", "", "", errors.New("image reference is empty")
	}

	// If the image reference omits the registry host, prepend the selected source registry host.
	if extractImageHost(rawRef) == "" {
		h, hostErr := sourceReg.Host()
		if hostErr != nil {
			return "", "", "", fmt.Errorf("base image has no registry host and source registry is invalid: %w", hostErr)
		}
		rawRef = h + "/" + strings.TrimLeft(rawRef, "/")
	}

	parsed, err := registry.ParseReference(rawRef)
	if err != nil {
		return "", "", "", err
	}
	if parsed.Reference == "" {
		parsed.Reference = "latest"
	}

	return parsed.Registry, parsed.Repository, parsed.Reference, nil
}

func shortDigest(d digest.Digest) string {
	s := d.String()
	if len(s) > 19 {
		return s[:19]
	}
	return s
}

type countingWriter struct {
	w io.Writer
	n int64
}

func (c *countingWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n += int64(n)
	return n, err
}

func addTarDir(tw *tar.Writer, dirPath string, modTime time.Time) error {
	clean := strings.Trim(path.Clean(dirPath), "/")
	if clean == "" || clean == "." {
		return nil
	}
	parts := strings.Split(clean, "/")
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur = cur + "/" + p
		}
		if err := tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeDir,
			Name:     cur + "/",
			Mode:     0o755,
			ModTime:  modTime,
		}); err != nil {
			return err
		}
	}
	return nil
}

func addTarBytes(tw *tar.Writer, targetPath string, data []byte, mode int64, modTime time.Time) error {
	clean := strings.TrimLeft(path.Clean(targetPath), "/")
	if dir := path.Dir(clean); dir != "." && dir != "" {
		if err := addTarDir(tw, dir, modTime); err != nil {
			return err
		}
	}
	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     clean,
		Mode:     mode,
		Size:     int64(len(data)),
		ModTime:  modTime,
	}); err != nil {
		return err
	}
	_, err := tw.Write(data)
	return err
}

func addFileToTar(tw *tar.Writer, srcPath, targetPath string, mode int64, modTime time.Time) error {
	f, err := os.Open(srcPath) //nolint:gosec // temp upload file managed by server
	if err != nil {
		return err
	}
	defer f.Close()

	info, err := f.Stat()
	if err != nil {
		return err
	}

	if err := tw.WriteHeader(&tar.Header{
		Typeflag: tar.TypeReg,
		Name:     strings.TrimLeft(path.Clean(targetPath), "/"),
		Mode:     mode,
		Size:     info.Size(),
		ModTime:  modTime,
	}); err != nil {
		return err
	}

	_, err = io.Copy(tw, f)
	return err
}

// repackFrontendArchive safely reads a .zip, .tar.gz/.tgz, or .tar frontend bundle,
// strips an optional single top-level directory (such as "dist/" or "build/"),
// and writes every regular file under destPrefix in tw.
func repackFrontendArchive(tw *tar.Writer, archivePath, destPrefix string, modTime time.Time) (int, error) {
	lower := strings.ToLower(archivePath)
	if strings.HasSuffix(lower, ".zip") {
		return repackZipArchive(tw, archivePath, destPrefix, modTime)
	}
	return repackTarArchive(tw, archivePath, destPrefix, modTime)
}

func sanitizeArchiveEntryPath(raw string) (string, bool) {
	p := strings.ReplaceAll(raw, "\\", "/")
	p = path.Clean(p)
	p = strings.TrimLeft(p, "/")
	if p == "" || p == "." || p == ".." || strings.HasPrefix(p, "../") {
		return "", false
	}
	if strings.HasPrefix(p, "__MACOSX/") || path.Base(p) == ".DS_Store" {
		return "", false
	}
	return p, true
}

func detectCommonTopDir(entries []string) string {
	if len(entries) == 0 {
		return ""
	}
	var common string
	for _, entry := range entries {
		slash := strings.IndexByte(entry, '/')
		if slash <= 0 {
			return ""
		}
		top := entry[:slash]
		if common == "" {
			common = top
		} else if common != top {
			return ""
		}
	}
	return common
}

func repackZipArchive(tw *tar.Writer, archivePath, destPrefix string, modTime time.Time) (int, error) {
	zr, err := zip.OpenReader(archivePath)
	if err != nil {
		return 0, fmt.Errorf("opening zip archive: %w", err)
	}
	defer zr.Close()

	if len(zr.File) > maxArchiveEntries {
		return 0, fmt.Errorf("archive contains too many entries (max %d)", maxArchiveEntries)
	}

	type zipItem struct {
		file *zip.File
		rel  string
	}
	items := make([]zipItem, 0, len(zr.File))
	relPaths := make([]string, 0, len(zr.File))
	for _, f := range zr.File {
		if f.FileInfo().IsDir() || f.Mode()&os.ModeSymlink != 0 {
			continue
		}
		rel, ok := sanitizeArchiveEntryPath(f.Name)
		if !ok {
			continue
		}
		items = append(items, zipItem{file: f, rel: rel})
		relPaths = append(relPaths, rel)
	}

	if len(items) == 0 {
		return 0, errors.New("frontend zip archive contains no regular files")
	}

	stripDir := detectCommonTopDir(relPaths)
	createdDirs := map[string]bool{}
	var totalBytes int64

	if err := addTarDir(tw, destPrefix, modTime); err != nil {
		return 0, err
	}
	createdDirs[strings.Trim(destPrefix, "/")] = true

	for _, item := range items {
		rel := item.rel
		if stripDir != "" {
			rel = strings.TrimPrefix(rel, stripDir+"/")
		}
		if rel == "" {
			continue
		}

		target := path.Join(destPrefix, rel)
		dir := path.Dir(target)
		if !createdDirs[dir] {
			if err := addTarDir(tw, dir, modTime); err != nil {
				return 0, err
			}
			createdDirs[dir] = true
		}

		rc, err := item.file.Open()
		if err != nil {
			return 0, err
		}
		size := int64(item.file.UncompressedSize64)
		totalBytes += size
		if totalBytes > maxExtractedArchiveSize {
			_ = rc.Close()
			return 0, errors.New("frontend archive exceeds 1 GiB uncompressed limit")
		}

		if err := tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg,
			Name:     strings.TrimLeft(target, "/"),
			Mode:     0o644,
			Size:     size,
			ModTime:  modTime,
		}); err != nil {
			_ = rc.Close()
			return 0, err
		}

		written, copyErr := io.Copy(tw, io.LimitReader(rc, size+1))
		_ = rc.Close()
		if copyErr != nil {
			return 0, copyErr
		}
		if written != size {
			return 0, fmt.Errorf("zip entry %q size mismatch", item.rel)
		}
	}

	return len(items), nil
}

func repackTarArchive(tw *tar.Writer, archivePath, destPrefix string, modTime time.Time) (int, error) {
	// First pass: collect regular entry paths to detect common top-level folder (e.g. dist/).
	relPaths, err := scanTarEntries(archivePath)
	if err != nil {
		return 0, err
	}
	if len(relPaths) == 0 {
		return 0, errors.New("frontend tar archive contains no regular files")
	}
	stripDir := detectCommonTopDir(relPaths)

	f, err := os.Open(archivePath) //nolint:gosec // managed upload file
	if err != nil {
		return 0, err
	}
	defer f.Close()

	var reader io.Reader = f
	if isGzipFile(archivePath) {
		gz, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return 0, fmt.Errorf("opening gzip stream: %w", gzErr)
		}
		defer gz.Close()
		reader = gz
	}

	tr := tar.NewReader(reader)
	createdDirs := map[string]bool{}
	if err := addTarDir(tw, destPrefix, modTime); err != nil {
		return 0, err
	}
	createdDirs[strings.Trim(destPrefix, "/")] = true

	var (
		count      int
		totalBytes int64
	)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return 0, fmt.Errorf("reading tar archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		rel, ok := sanitizeArchiveEntryPath(hdr.Name)
		if !ok {
			continue
		}
		if stripDir != "" {
			rel = strings.TrimPrefix(rel, stripDir+"/")
		}
		if rel == "" {
			continue
		}

		totalBytes += hdr.Size
		if totalBytes > maxExtractedArchiveSize {
			return 0, errors.New("frontend archive exceeds 1 GiB uncompressed limit")
		}

		target := path.Join(destPrefix, rel)
		dir := path.Dir(target)
		if !createdDirs[dir] {
			if err := addTarDir(tw, dir, modTime); err != nil {
				return 0, err
			}
			createdDirs[dir] = true
		}

		if err := tw.WriteHeader(&tar.Header{
			Typeflag: tar.TypeReg,
			Name:     strings.TrimLeft(target, "/"),
			Mode:     0o644,
			Size:     hdr.Size,
			ModTime:  modTime,
		}); err != nil {
			return 0, err
		}
		if _, err := io.CopyN(tw, tr, hdr.Size); err != nil {
			return 0, err
		}
		count++
	}

	return count, nil
}

func scanTarEntries(archivePath string) ([]string, error) {
	f, err := os.Open(archivePath) //nolint:gosec // managed upload file
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var reader io.Reader = f
	if isGzipFile(archivePath) {
		gz, gzErr := gzip.NewReader(f)
		if gzErr != nil {
			return nil, fmt.Errorf("opening gzip stream: %w", gzErr)
		}
		defer gz.Close()
		reader = gz
	}

	tr := tar.NewReader(reader)
	var entries []string
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("scanning tar archive: %w", err)
		}
		if hdr.Typeflag != tar.TypeReg && hdr.Typeflag != tar.TypeRegA {
			continue
		}
		if rel, ok := sanitizeArchiveEntryPath(hdr.Name); ok {
			entries = append(entries, rel)
			if len(entries) > maxArchiveEntries {
				return nil, fmt.Errorf("archive contains too many entries (max %d)", maxArchiveEntries)
			}
		}
	}
	return entries, nil
}

func isGzipFile(filePath string) bool {
	ext := strings.ToLower(filepath.Ext(filePath))
	if ext == ".gz" || ext == ".tgz" {
		return true
	}
	f, err := os.Open(filePath) //nolint:gosec // managed upload file
	if err != nil {
		return false
	}
	defer f.Close()

	var magic [2]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil {
		return false
	}
	return magic[0] == 0x1f && magic[1] == 0x8b
}
