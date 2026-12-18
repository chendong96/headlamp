/*
 * Copyright 2026 The Kubernetes Authors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 * http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { Icon } from '@iconify/react';
import Alert from '@mui/material/Alert';
import Autocomplete from '@mui/material/Autocomplete';
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Checkbox from '@mui/material/Checkbox';
import Chip from '@mui/material/Chip';
import CircularProgress from '@mui/material/CircularProgress';
import Divider from '@mui/material/Divider';
import FormControl from '@mui/material/FormControl';
import FormControlLabel from '@mui/material/FormControlLabel';
import Grid from '@mui/material/Grid';
import IconButton from '@mui/material/IconButton';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Radio from '@mui/material/Radio';
import RadioGroup from '@mui/material/RadioGroup';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import TextField from '@mui/material/TextField';
import ToggleButton from '@mui/material/ToggleButton';
import ToggleButtonGroup from '@mui/material/ToggleButtonGroup';
import Typography from '@mui/material/Typography';
import React, { useEffect, useMemo, useRef, useState } from 'react';
import {
  ArtifactType,
  BuildEngine,
  createTask,
  DeploymentSummary,
  DevOpsConfigView,
  EnvVarItem,
  ExecutionMode,
  extractRegistryHost,
  listClusterNamespaces,
  listNamespaceDeployments,
  listProjects,
  listRepositories,
  listTags,
  previewDockerfile,
  TaskRecord,
  TaskRequestPayload,
  updateDevOpsSettings,
} from './devopsApi';

interface BuildReleaseFormProps {
  config: DevOpsConfigView;
  clusterNames: string[];
  defaultCluster?: string | null;
  onGoToRegistries: () => void;
  onConfigUpdated?: () => Promise<void>;
  onTaskCreated: (task: TaskRecord) => void;
}

type BaseImagePickMode = 'preset' | 'harbor' | 'manual';
const CUSTOM_PROJECT_VALUE = '__custom__';

export default function BuildReleaseForm({
  config,
  clusterNames,
  defaultCluster,
  onGoToRegistries,
  onConfigUpdated,
  onTaskCreated,
}: BuildReleaseFormProps) {
  const fileInputRef = useRef<HTMLInputElement | null>(null);

  const [artifactType, setArtifactType] = useState<ArtifactType>('jar');
  const [engine, setEngine] = useState<BuildEngine>('oci');
  const [mode, setMode] = useState<ExecutionMode>('build-and-deploy');
  const [file, setFile] = useState<File | null>(null);

  const [basePickMode, setBasePickMode] = useState<BaseImagePickMode>(
    config.baseImages.length > 0 ? 'preset' : 'harbor'
  );
  const [sourceRegistryId, setSourceRegistryId] = useState<string>(config.registries[0]?.id || '');
  const [baseImage, setBaseImage] = useState<string>(config.baseImages[0]?.image || '');

  // Live Harbor / Registry browser states for base image selection.
  const [harborSearch, setHarborSearch] = useState('');
  const [harborRepos, setHarborRepos] = useState<string[]>([]);
  const [loadingRepos, setLoadingRepos] = useState(false);
  const [selectedRepo, setSelectedRepo] = useState('');
  const [harborTags, setHarborTags] = useState<string[]>([]);
  const [loadingTags, setLoadingTags] = useState(false);

  const [targetRegistryId, setTargetRegistryId] = useState<string>(config.registries[0]?.id || '');
  const [targetProjects, setTargetProjects] = useState<string[]>([]);
  const [loadingProjects, setLoadingProjects] = useState(false);
  const [targetProject, setTargetProject] = useState('library');
  const [customProjectMode, setCustomProjectMode] = useState(false);
  const [targetImageName, setTargetImageName] = useState('demo-service');
  const [targetTag, setTargetTag] = useState('v1.0.0');

  // JAR & Frontend build options
  const [javaOpts, setJavaOpts] = useState('-Xms256m -Xmx512m');
  const [extraArgs, setExtraArgs] = useState('');
  const [workDir, setWorkDir] = useState('/app');
  const [appPort, setAppPort] = useState<number>(8080);
  const [nginxRoot, setNginxRoot] = useState('/usr/share/nginx/html');
  const [spaFallback, setSpaFallback] = useState(true);
  const [customNginxConf, setCustomNginxConf] = useState('');
  const [targetArch, setTargetArch] = useState('amd64');

  // Kaniko options
  const [kanikoImage, setKanikoImage] = useState(config.defaultKanikoImage || '');
  const [helperImage, setHelperImage] = useState(config.defaultHelperImage || '');
  const [buildCluster, setBuildCluster] = useState(defaultCluster || clusterNames[0] || '');
  const [buildNamespace, setBuildNamespace] = useState(config.defaultBuildNamespace || 'default');
  const [buildServiceAccount, setBuildServiceAccount] = useState(
    config.defaultBuildServiceAccount || ''
  );
  const [contextServerURL, setContextServerURL] = useState(config.contextServerURL || '');
  const [customDockerfile, setCustomDockerfile] = useState('');
  const [savingKanikoDefaults, setSavingKanikoDefaults] = useState(false);
  const [kanikoSavedNotice, setKanikoSavedNotice] = useState<string | null>(null);

  // Deploy options
  const [deployCluster, setDeployCluster] = useState(defaultCluster || clusterNames[0] || '');
  const [deployNamespace, setDeployNamespace] = useState('default');
  const [namespaces, setNamespaces] = useState<string[]>([]);
  const [existingDeployments, setExistingDeployments] = useState<DeploymentSummary[]>([]);
  const [appName, setAppName] = useState('demo-service');
  const [replicas, setReplicas] = useState<number>(1);
  const [containerPort, setContainerPort] = useState<number>(8080);
  const [imagePullPolicy, setImagePullPolicy] = useState('Always');
  const [createPullSecret, setCreatePullSecret] = useState(true);
  const [imagePullSecretName, setImagePullSecretName] = useState('');
  const [cpuRequest, setCpuRequest] = useState('100m');
  const [cpuLimit, setCpuLimit] = useState('1000m');
  const [memoryRequest, setMemoryRequest] = useState('256Mi');
  const [memoryLimit, setMemoryLimit] = useState('1Gi');
  const [deployEnv, setDeployEnv] = useState<EnvVarItem[]>([]);
  const [createService, setCreateService] = useState(true);
  const [serviceType, setServiceType] = useState<'ClusterIP' | 'NodePort'>('ClusterIP');
  const [servicePort, setServicePort] = useState<number>(80);
  const [nodePort, setNodePort] = useState<string>('');

  const [submitting, setSubmitting] = useState(false);
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!targetRegistryId && config.registries.length > 0) {
      setTargetRegistryId(config.registries[0].id);
    }
    if (!sourceRegistryId && config.registries.length > 0) {
      setSourceRegistryId(config.registries[0].id);
    }
  }, [config.registries, sourceRegistryId, targetRegistryId]);

  useEffect(() => {
    setKanikoImage(config.defaultKanikoImage || '');
    setHelperImage(config.defaultHelperImage || '');
    setBuildNamespace(config.defaultBuildNamespace || 'default');
    setBuildServiceAccount(config.defaultBuildServiceAccount || '');
    setContextServerURL(config.contextServerURL || '');
  }, [
    config.defaultKanikoImage,
    config.defaultHelperImage,
    config.defaultBuildNamespace,
    config.defaultBuildServiceAccount,
    config.contextServerURL,
  ]);

  useEffect(() => {
    if (!deployCluster && (defaultCluster || clusterNames.length > 0)) {
      setDeployCluster(defaultCluster || clusterNames[0]);
    }
    if (!buildCluster && (defaultCluster || clusterNames.length > 0)) {
      setBuildCluster(defaultCluster || clusterNames[0]);
    }
  }, [clusterNames, defaultCluster, deployCluster, buildCluster]);

  const refreshTargetProjects = async (registryId: string) => {
    if (!registryId) {
      setTargetProjects([]);
      return;
    }
    setLoadingProjects(true);
    try {
      const res = await listProjects(registryId);
      const list = res.projects || [];
      setTargetProjects(list);
      if (list.length > 0) {
        setCustomProjectMode(false);
        setTargetProject(prev => (list.includes(prev) ? prev : list[0]));
      }
    } catch {
      setTargetProjects([]);
    } finally {
      setLoadingProjects(false);
    }
  };

  useEffect(() => {
    if (!targetRegistryId) {
      setTargetProjects([]);
      return;
    }
    let cancelled = false;
    setLoadingProjects(true);
    listProjects(targetRegistryId)
      .then(res => {
        if (cancelled) {
          return;
        }
        const list = res.projects || [];
        setTargetProjects(list);
        if (list.length > 0) {
          setCustomProjectMode(false);
          setTargetProject(prev => (list.includes(prev) ? prev : list[0]));
        }
      })
      .catch(() => {
        if (!cancelled) {
          setTargetProjects([]);
        }
      })
      .finally(() => {
        if (!cancelled) {
          setLoadingProjects(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [targetRegistryId]);

  useEffect(() => {
    if (!deployCluster) {
      setNamespaces([]);
      return;
    }
    let cancelled = false;
    listClusterNamespaces(deployCluster)
      .then(list => {
        if (!cancelled) {
          setNamespaces(list);
          if (list.length > 0 && !list.includes(deployNamespace)) {
            setDeployNamespace(list.includes('default') ? 'default' : list[0]);
          }
        }
      })
      .catch(() => {
        if (!cancelled) {
          setNamespaces([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [deployCluster]);

  useEffect(() => {
    if (!deployCluster || !deployNamespace) {
      setExistingDeployments([]);
      return;
    }
    let cancelled = false;
    listNamespaceDeployments(deployCluster, deployNamespace)
      .then(list => {
        if (!cancelled) {
          setExistingDeployments(list);
        }
      })
      .catch(() => {
        if (!cancelled) {
          setExistingDeployments([]);
        }
      });
    return () => {
      cancelled = true;
    };
  }, [deployCluster, deployNamespace]);

  const matchingPresets = useMemo(
    () =>
      config.baseImages.filter(
        img => img.artifactType === 'any' || img.artifactType === artifactType
      ),
    [config.baseImages, artifactType]
  );

  const presetImageOptions = useMemo(
    () => Array.from(new Set(config.baseImages.map(b => b.image).filter(Boolean))),
    [config.baseImages]
  );

  const selectedTargetRegistry = config.registries.find(r => r.id === targetRegistryId);
  const cleanProject = targetProject.trim().replace(/^\/+|\/+$/g, '');
  const cleanImageName = targetImageName.trim().replace(/^\/+|\/+$/g, '');
  const targetRepository = cleanProject ? `${cleanProject}/${cleanImageName}` : cleanImageName;
  const fullTargetImagePreview = selectedTargetRegistry
    ? `${extractRegistryHost(selectedTargetRegistry.url)}/${targetRepository}:${targetTag}`
    : `${targetRepository}:${targetTag}`;

  const generatedDockerfile = useMemo(
    () =>
      previewDockerfile(
        {
          artifactType,
          baseImage,
          build: {
            javaOpts,
            extraArgs,
            workDir,
            appPort,
            nginxRoot,
            spaFallback,
            customNginxConf,
            customDockerfile,
          },
        },
        file?.name || (artifactType === 'jar' ? 'app.jar' : 'dist.zip')
      ),
    [
      artifactType,
      baseImage,
      javaOpts,
      extraArgs,
      workDir,
      appPort,
      nginxRoot,
      spaFallback,
      customNginxConf,
      customDockerfile,
      file,
    ]
  );

  const handleArtifactTypeChange = (next: ArtifactType) => {
    setArtifactType(next);
    setFile(null);
    if (next === 'custom') {
      setEngine('kaniko');
    }
    if (next === 'frontend') {
      setAppPort(80);
      setContainerPort(80);
      setServicePort(80);
    } else if (next === 'jar') {
      setAppPort(8080);
      setContainerPort(8080);
      setServicePort(8080);
    }
  };

  const handleQueryHarborRepos = async () => {
    if (!sourceRegistryId) {
      return;
    }
    setLoadingRepos(true);
    setSelectedRepo('');
    setHarborTags([]);
    setError(null);
    try {
      const res = await listRepositories(sourceRegistryId, harborSearch);
      setHarborRepos(res.repositories || []);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingRepos(false);
    }
  };

  const handlePickHarborRepo = async (repo: string) => {
    setSelectedRepo(repo);
    if (!sourceRegistryId || !repo) {
      setHarborTags([]);
      return;
    }
    setLoadingTags(true);
    setError(null);
    try {
      const res = await listTags(sourceRegistryId, repo);
      setHarborTags(res.tags || []);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setLoadingTags(false);
    }
  };

  const handlePickHarborTag = (tag: string) => {
    const srcReg = config.registries.find(r => r.id === sourceRegistryId);
    if (!srcReg || !selectedRepo || !tag) {
      return;
    }
    setBaseImage(`${extractRegistryHost(srcReg.url)}/${selectedRepo}:${tag}`);
  };

  const handleSelectExistingDeployment = (name: string) => {
    setAppName(name);
    const dep = existingDeployments.find(d => d.name === name);
    if (dep) {
      setReplicas(dep.replicas || 1);
      if (dep.containerPort > 0) {
        setContainerPort(dep.containerPort);
      }
    }
  };

  const handleSaveKanikoDefaults = async () => {
    setSavingKanikoDefaults(true);
    setKanikoSavedNotice(null);
    setError(null);
    try {
      await updateDevOpsSettings({
        defaultKanikoImage: kanikoImage.trim(),
        defaultHelperImage: helperImage.trim(),
        defaultBuildNamespace: buildNamespace.trim() || 'default',
        defaultBuildServiceAccount: buildServiceAccount.trim(),
        contextServerURL: contextServerURL.trim(),
      });
      if (onConfigUpdated) {
        await onConfigUpdated();
      }
      setKanikoSavedNotice('已保存为默认配置，后续打开页面将自动填充');
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSavingKanikoDefaults(false);
    }
  };

  const handleSubmit = async () => {
    setError(null);
    if (artifactType !== 'custom' && !file) {
      setError('请先上传构建产物文件（.jar 或前端 .zip / .tar.gz 压缩包）');
      return;
    }
    if (!targetRegistryId) {
      setError('请先在「仓库与基础镜像」中配置目标私有镜像仓库');
      return;
    }
    if (engine === 'kaniko' && !kanikoImage.trim()) {
      setError(
        '未配置内网 Kaniko Executor 镜像，请填写私有仓库中的 Kaniko 镜像地址，或在「仓库与基础镜像 → Kaniko 构建默认设置」中保存默认值'
      );
      return;
    }

    const payload: TaskRequestPayload = {
      engine,
      mode,
      artifactType,
      sourceRegistryId: sourceRegistryId || undefined,
      targetRegistryId,
      baseImage: baseImage.trim(),
      targetRepository: targetRepository.trim(),
      targetTag: targetTag.trim(),
      build: {
        javaOpts,
        extraArgs,
        workDir,
        appPort,
        nginxRoot,
        spaFallback,
        customNginxConf,
        targetArch,
        kanikoImage,
        helperImage,
        buildCluster,
        buildNamespace,
        buildServiceAccount,
        contextServerURL,
        customDockerfile: engine === 'kaniko' ? customDockerfile : '',
      },
      deploy: {
        cluster: deployCluster,
        namespace: deployNamespace,
        appName: appName.trim(),
        replicas,
        containerPort,
        imagePullPolicy,
        createPullSecret,
        imagePullSecretName: imagePullSecretName.trim(),
        env: deployEnv.filter(e => e.name.trim() !== ''),
        cpuRequest,
        cpuLimit,
        memoryRequest,
        memoryLimit,
        createService,
        serviceType,
        servicePort,
        nodePort: nodePort ? Number(nodePort) : undefined,
      },
    };

    setSubmitting(true);
    try {
      const task = await createTask(payload, file);
      onTaskCreated(task);
    } catch (err) {
      setError(err instanceof Error ? err.message : String(err));
    } finally {
      setSubmitting(false);
    }
  };

  return (
    <Stack spacing={3}>
      {config.registries.length === 0 && (
        <Alert
          severity="warning"
          action={
            <Button color="inherit" size="small" onClick={onGoToRegistries}>
              去配置仓库
            </Button>
          }
        >
          当前尚未配置私有镜像仓库。请先添加一个内网 Harbor 或 Docker Registry v2 仓库后再执行打包。
        </Alert>
      )}

      {error && (
        <Alert severity="error" onClose={() => setError(null)}>
          {error}
        </Alert>
      )}

      {/* 1. 产物上传与构建引擎 */}
      <Card variant="outlined">
        <CardContent>
          <Typography variant="h6" gutterBottom>
            1. 选择产物类型与构建引擎
          </Typography>
          <Grid container spacing={2.5}>
            <Grid item xs={12} md={6}>
              <Typography variant="subtitle2" gutterBottom>
                产物类型
              </Typography>
              <ToggleButtonGroup
                exclusive
                size="small"
                color="primary"
                value={artifactType}
                onChange={(_, val) => val && handleArtifactTypeChange(val)}
              >
                <ToggleButton value="jar">Java JAR 包</ToggleButton>
                <ToggleButton value="frontend">前端压缩包 (.zip / .tar.gz)</ToggleButton>
                <ToggleButton value="custom">自定义 Dockerfile</ToggleButton>
              </ToggleButtonGroup>
            </Grid>

            <Grid item xs={12} md={6}>
              <Typography variant="subtitle2" gutterBottom>
                构建引擎
              </Typography>
              <ToggleButtonGroup
                exclusive
                size="small"
                color="primary"
                value={engine}
                onChange={(_, val) => val && setEngine(val)}
              >
                <ToggleButton value="oci" disabled={artifactType === 'custom'}>
                  纯 Go OCI（免 Docker · 秒级）
                </ToggleButton>
                <ToggleButton value="kaniko">K8s Kaniko Job（支持 RUN）</ToggleButton>
              </ToggleButtonGroup>
            </Grid>

            <Grid item xs={12}>
              <Box
                onClick={() => fileInputRef.current?.click()}
                sx={{
                  border: '2px dashed',
                  borderColor: file ? 'success.main' : 'divider',
                  borderRadius: 2,
                  p: 2.5,
                  textAlign: 'center',
                  cursor: 'pointer',
                  bgcolor: 'action.hover',
                }}
              >
                <input
                  ref={fileInputRef}
                  type="file"
                  hidden
                  accept={
                    artifactType === 'jar'
                      ? '.jar'
                      : artifactType === 'frontend'
                      ? '.zip,.tar.gz,.tgz,.tar'
                      : undefined
                  }
                  onChange={e => {
                    const picked = e.target.files?.[0] || null;
                    setFile(picked);
                    if (picked) {
                      const stem = picked.name
                        .replace(/\.(jar|zip|tar\.gz|tgz|tar)$/i, '')
                        .toLowerCase()
                        .replace(/[^a-z0-9-]+/g, '-')
                        .replace(/^-+|-+$/g, '');
                      if (stem) {
                        setAppName(stem.slice(0, 50));
                        setTargetImageName(stem.slice(0, 50));
                      }
                    }
                  }}
                />
                <Icon icon="mdi:cloud-upload-outline" width={36} />
                <Typography variant="body1" fontWeight={600} mt={0.5}>
                  {file
                    ? `已选择：${file.name}（${(file.size / 1024 / 1024).toFixed(2)} MiB）`
                    : artifactType === 'jar'
                    ? '点击上传 Spring Boot / Java .jar 文件'
                    : artifactType === 'frontend'
                    ? '点击上传前端构建产物压缩包（.zip / .tar.gz / .tgz，自动识别 dist 目录）'
                    : '可选：上传供自定义 Dockerfile COPY 使用的产物文件'}
                </Typography>
                <Typography variant="caption" color="text.secondary">
                  单文件上限 {config.maxUploadMB} MiB，全程内网处理，无需公网依赖
                </Typography>
              </Box>
            </Grid>
          </Grid>
        </CardContent>
      </Card>

      {/* 2. 基础镜像与打包配置 */}
      <Card variant="outlined">
        <CardContent>
          <Typography variant="h6" gutterBottom>
            2. 基础镜像与构建配置
          </Typography>

          {artifactType !== 'custom' && (
            <Stack spacing={2} mb={3}>
              <Stack direction="row" spacing={1} alignItems="center" flexWrap="wrap">
                <Typography variant="subtitle2">基础镜像来源：</Typography>
                <ToggleButtonGroup
                  exclusive
                  size="small"
                  value={basePickMode}
                  onChange={(_, v) => v && setBasePickMode(v)}
                >
                  <ToggleButton value="preset">预置清单（{matchingPresets.length}）</ToggleButton>
                  <ToggleButton value="harbor">从 Harbor / Registry 实时选择</ToggleButton>
                  <ToggleButton value="manual">手动输入</ToggleButton>
                </ToggleButtonGroup>
              </Stack>

              {basePickMode === 'preset' && (
                <FormControl fullWidth size="small">
                  <InputLabel>选择预置基础镜像</InputLabel>
                  <Select
                    label="选择预置基础镜像"
                    value={baseImage}
                    onChange={e => {
                      const imgRef = e.target.value;
                      setBaseImage(imgRef);
                      const found = config.baseImages.find(b => b.image === imgRef);
                      if (found?.registryId) {
                        setSourceRegistryId(found.registryId);
                      }
                      if (found?.defaultPort) {
                        setAppPort(found.defaultPort);
                        setContainerPort(found.defaultPort);
                      }
                    }}
                  >
                    {matchingPresets.map(img => (
                      <MenuItem key={img.id} value={img.image}>
                        {img.name} — {img.image}
                      </MenuItem>
                    ))}
                  </Select>
                </FormControl>
              )}

              {basePickMode === 'harbor' && (
                <Grid container spacing={1.5} alignItems="center">
                  <Grid item xs={12} md={3}>
                    <FormControl fullWidth size="small">
                      <InputLabel>基础镜像仓库</InputLabel>
                      <Select
                        label="基础镜像仓库"
                        value={sourceRegistryId}
                        onChange={e => {
                          setSourceRegistryId(e.target.value);
                          setHarborRepos([]);
                          setSelectedRepo('');
                          setHarborTags([]);
                        }}
                      >
                        {config.registries.map(r => (
                          <MenuItem key={r.id} value={r.id}>
                            {r.name}
                          </MenuItem>
                        ))}
                      </Select>
                    </FormControl>
                  </Grid>
                  <Grid item xs={8} md={3}>
                    <TextField
                      fullWidth
                      size="small"
                      label="搜索关键字（如 jdk / nginx）"
                      value={harborSearch}
                      onChange={e => setHarborSearch(e.target.value)}
                    />
                  </Grid>
                  <Grid item xs={4} md={2}>
                    <Button
                      fullWidth
                      variant="outlined"
                      onClick={handleQueryHarborRepos}
                      disabled={loadingRepos || !sourceRegistryId}
                    >
                      {loadingRepos ? <CircularProgress size={18} /> : '拉取镜像'}
                    </Button>
                  </Grid>
                  <Grid item xs={6} md={2}>
                    <FormControl fullWidth size="small" disabled={harborRepos.length === 0}>
                      <InputLabel>选择镜像</InputLabel>
                      <Select
                        label="选择镜像"
                        value={selectedRepo}
                        onChange={e => handlePickHarborRepo(e.target.value)}
                      >
                        {harborRepos.map(r => (
                          <MenuItem key={r} value={r}>
                            {r}
                          </MenuItem>
                        ))}
                      </Select>
                    </FormControl>
                  </Grid>
                  <Grid item xs={6} md={2}>
                    <FormControl
                      fullWidth
                      size="small"
                      disabled={loadingTags || harborTags.length === 0}
                    >
                      <InputLabel>选择 Tag</InputLabel>
                      <Select
                        label="选择 Tag"
                        value=""
                        onChange={e => handlePickHarborTag(e.target.value)}
                      >
                        {harborTags.map(t => (
                          <MenuItem key={t} value={t}>
                            {t}
                          </MenuItem>
                        ))}
                      </Select>
                    </FormControl>
                  </Grid>
                </Grid>
              )}

              <Grid container spacing={2}>
                <Grid item xs={12} md={8}>
                  <TextField
                    fullWidth
                    size="small"
                    required
                    label="当前选定基础镜像"
                    placeholder="例如：harbor.internal/library/eclipse-temurin:17-jre"
                    value={baseImage}
                    onChange={e => setBaseImage(e.target.value)}
                  />
                </Grid>
                <Grid item xs={12} md={4}>
                  <FormControl fullWidth size="small">
                    <InputLabel>基础镜像认证仓库</InputLabel>
                    <Select
                      label="基础镜像认证仓库"
                      value={sourceRegistryId}
                      onChange={e => setSourceRegistryId(e.target.value)}
                    >
                      <MenuItem value="">自动按域名匹配</MenuItem>
                      {config.registries.map(r => (
                        <MenuItem key={r.id} value={r.id}>
                          {r.name}
                        </MenuItem>
                      ))}
                    </Select>
                  </FormControl>
                </Grid>
              </Grid>
            </Stack>
          )}

          <Divider sx={{ my: 2 }} />

          {/* 目标镜像配置 */}
          <Grid container spacing={2} mb={2} alignItems="center">
            <Grid item xs={12} md={3.5}>
              <FormControl fullWidth size="small" required>
                <InputLabel>推送目标仓库</InputLabel>
                <Select
                  label="推送目标仓库"
                  value={targetRegistryId}
                  onChange={e => setTargetRegistryId(e.target.value)}
                >
                  {config.registries.map(r => (
                    <MenuItem key={r.id} value={r.id}>
                      {r.name} ({r.url})
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            </Grid>
            <Grid item xs={12} md={3}>
              {targetProjects.length > 0 && !customProjectMode ? (
                <Stack direction="row" spacing={0.5} alignItems="center">
                  <FormControl fullWidth size="small" required>
                    <InputLabel>目标项目（Project）</InputLabel>
                    <Select
                      label="目标项目（Project）"
                      value={targetProjects.includes(targetProject) ? targetProject : ''}
                      onChange={e => {
                        if (e.target.value === CUSTOM_PROJECT_VALUE) {
                          setCustomProjectMode(true);
                        } else {
                          setTargetProject(e.target.value);
                        }
                      }}
                    >
                      {targetProjects.map(p => (
                        <MenuItem key={p} value={p}>
                          {p}
                        </MenuItem>
                      ))}
                      <MenuItem value={CUSTOM_PROJECT_VALUE}>手动输入其他项目名...</MenuItem>
                    </Select>
                  </FormControl>
                  <IconButton
                    size="small"
                    aria-label="刷新项目列表"
                    disabled={loadingProjects}
                    onClick={() => refreshTargetProjects(targetRegistryId)}
                  >
                    {loadingProjects ? <CircularProgress size={16} /> : <Icon icon="mdi:refresh" />}
                  </IconButton>
                </Stack>
              ) : (
                <Stack direction="row" spacing={0.5} alignItems="center">
                  <TextField
                    fullWidth
                    size="small"
                    label="目标项目（Project）"
                    placeholder="例如：cicd / library"
                    value={targetProject}
                    onChange={e => setTargetProject(e.target.value)}
                  />
                  <IconButton
                    size="small"
                    aria-label="拉取已有项目列表"
                    disabled={loadingProjects || !targetRegistryId}
                    onClick={() => refreshTargetProjects(targetRegistryId)}
                  >
                    {loadingProjects ? <CircularProgress size={16} /> : <Icon icon="mdi:refresh" />}
                  </IconButton>
                </Stack>
              )}
            </Grid>
            <Grid item xs={12} md={3.5}>
              <TextField
                fullWidth
                size="small"
                required
                label="目标镜像名"
                placeholder="例如：mytest"
                value={targetImageName}
                onChange={e => setTargetImageName(e.target.value)}
              />
            </Grid>
            <Grid item xs={12} md={2}>
              <TextField
                fullWidth
                size="small"
                required
                label="镜像标签（Tag）"
                placeholder="例如：v1.0.0"
                value={targetTag}
                onChange={e => setTargetTag(e.target.value)}
              />
            </Grid>
            <Grid item xs={12}>
              <Typography variant="caption" color="text.secondary">
                推送完整地址预览：
                <Box component="span" sx={{ fontFamily: 'monospace', fontWeight: 600, ml: 0.5 }}>
                  {fullTargetImagePreview}
                </Box>
              </Typography>
            </Grid>
          </Grid>

          {/* 产物专属参数 */}
          {artifactType === 'jar' && (
            <Grid container spacing={2}>
              <Grid item xs={12} md={4}>
                <TextField
                  fullWidth
                  size="small"
                  label="JAVA_OPTS"
                  value={javaOpts}
                  onChange={e => setJavaOpts(e.target.value)}
                />
              </Grid>
              <Grid item xs={12} md={3}>
                <TextField
                  fullWidth
                  size="small"
                  label="应用启动参数（可选）"
                  placeholder="--spring.profiles.active=prod"
                  value={extraArgs}
                  onChange={e => setExtraArgs(e.target.value)}
                />
              </Grid>
              <Grid item xs={6} md={2}>
                <TextField
                  fullWidth
                  size="small"
                  label="工作目录"
                  value={workDir}
                  onChange={e => setWorkDir(e.target.value)}
                />
              </Grid>
              <Grid item xs={6} md={1.5}>
                <TextField
                  fullWidth
                  size="small"
                  type="number"
                  label="暴露端口"
                  value={appPort}
                  onChange={e => {
                    const p = Number(e.target.value);
                    setAppPort(p);
                    setContainerPort(p);
                  }}
                />
              </Grid>
              <Grid item xs={12} md={1.5}>
                <FormControl fullWidth size="small">
                  <InputLabel>目标架构</InputLabel>
                  <Select
                    label="目标架构"
                    value={targetArch}
                    onChange={e => setTargetArch(e.target.value)}
                  >
                    <MenuItem value="amd64">amd64</MenuItem>
                    <MenuItem value="arm64">arm64</MenuItem>
                  </Select>
                </FormControl>
              </Grid>
            </Grid>
          )}

          {artifactType === 'frontend' && (
            <Stack spacing={2}>
              <Grid container spacing={2} alignItems="center">
                <Grid item xs={12} md={4}>
                  <TextField
                    fullWidth
                    size="small"
                    label="Nginx 静态根目录"
                    value={nginxRoot}
                    onChange={e => setNginxRoot(e.target.value)}
                  />
                </Grid>
                <Grid item xs={6} md={2}>
                  <TextField
                    fullWidth
                    size="small"
                    type="number"
                    label="监听端口"
                    value={appPort}
                    onChange={e => {
                      const p = Number(e.target.value);
                      setAppPort(p);
                      setContainerPort(p);
                    }}
                  />
                </Grid>
                <Grid item xs={6} md={2}>
                  <FormControl fullWidth size="small">
                    <InputLabel>目标架构</InputLabel>
                    <Select
                      label="目标架构"
                      value={targetArch}
                      onChange={e => setTargetArch(e.target.value)}
                    >
                      <MenuItem value="amd64">amd64</MenuItem>
                      <MenuItem value="arm64">arm64</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid item xs={12} md={4}>
                  <FormControlLabel
                    control={
                      <Checkbox
                        checked={spaFallback}
                        onChange={e => setSpaFallback(e.target.checked)}
                      />
                    }
                    label="自动注入 SPA 路由配置（try_files -> /index.html）"
                  />
                </Grid>
              </Grid>
              <TextField
                fullWidth
                size="small"
                multiline
                minRows={3}
                label="自定义 Nginx default.conf（留空则按上方开关自动生成）"
                placeholder="可填写 /api/ 反向代理等自定义 server {} 配置"
                value={customNginxConf}
                onChange={e => setCustomNginxConf(e.target.value)}
              />
            </Stack>
          )}

          {/* Kaniko 专属配置 */}
          {engine === 'kaniko' && (
            <Stack spacing={2} mt={2}>
              <Divider />
              <Stack direction="row" justifyContent="space-between" alignItems="center">
                <Typography variant="subtitle2">K8s Kaniko Job 构建配置</Typography>
                <Button
                  size="small"
                  variant="outlined"
                  disabled={savingKanikoDefaults}
                  startIcon={
                    savingKanikoDefaults ? (
                      <CircularProgress size={14} />
                    ) : (
                      <Icon icon="mdi:content-save-outline" />
                    )
                  }
                  onClick={handleSaveKanikoDefaults}
                >
                  {savingKanikoDefaults ? '保存中...' : '保存为默认配置'}
                </Button>
              </Stack>
              {kanikoSavedNotice && (
                <Alert severity="success" onClose={() => setKanikoSavedNotice(null)}>
                  {kanikoSavedNotice}
                </Alert>
              )}
              {!kanikoImage.trim() && (
                <Alert
                  severity="warning"
                  action={
                    <Button color="inherit" size="small" onClick={onGoToRegistries}>
                      去配置默认镜像
                    </Button>
                  }
                >
                  未配置内网 Kaniko Executor
                  镜像。为避免内网环境尝试拉取公网镜像，请填写私有仓库中的 Kaniko
                  镜像地址（填完后可点击右侧「保存为默认配置」持久化）。
                </Alert>
              )}
              <Grid container spacing={2}>
                <Grid item xs={12} md={4}>
                  <FormControl fullWidth size="small" required>
                    <InputLabel>执行构建的 K8s 集群</InputLabel>
                    <Select
                      label="执行构建的 K8s 集群"
                      value={buildCluster}
                      onChange={e => setBuildCluster(e.target.value)}
                    >
                      {clusterNames.map(c => (
                        <MenuItem key={c} value={c}>
                          {c}
                        </MenuItem>
                      ))}
                    </Select>
                  </FormControl>
                </Grid>
                <Grid item xs={12} md={4}>
                  <TextField
                    fullWidth
                    size="small"
                    label="构建 Namespace"
                    value={buildNamespace}
                    onChange={e => setBuildNamespace(e.target.value)}
                  />
                </Grid>
                <Grid item xs={12} md={4}>
                  <TextField
                    fullWidth
                    size="small"
                    label="构建 ServiceAccount（可选）"
                    value={buildServiceAccount}
                    onChange={e => setBuildServiceAccount(e.target.value)}
                  />
                </Grid>
                <Grid item xs={12} md={4}>
                  <Autocomplete
                    freeSolo
                    size="small"
                    options={presetImageOptions}
                    value={kanikoImage}
                    inputValue={kanikoImage}
                    onChange={(_, val) => setKanikoImage(typeof val === 'string' ? val : '')}
                    onInputChange={(_, val) => setKanikoImage(val)}
                    renderInput={params => (
                      <TextField
                        {...params}
                        required
                        label="内网 Kaniko Executor 镜像"
                        placeholder="例如：harbor.internal/cicd/executor:v1.23.2"
                      />
                    )}
                  />
                </Grid>
                <Grid item xs={12} md={4}>
                  <Autocomplete
                    freeSolo
                    size="small"
                    options={presetImageOptions}
                    value={helperImage}
                    inputValue={helperImage}
                    onChange={(_, val) => setHelperImage(typeof val === 'string' ? val : '')}
                    onInputChange={(_, val) => setHelperImage(val)}
                    renderInput={params => (
                      <TextField
                        {...params}
                        label="大包辅助镜像（可选，留空自动复用基础镜像）"
                        placeholder="留空自动复用基础镜像"
                      />
                    )}
                  />
                </Grid>
                <Grid item xs={12} md={4}>
                  <TextField
                    fullWidth
                    size="small"
                    label="集群内 Headlamp 地址（可选，留空自动通过 K8s API 流式上传）"
                    placeholder="留空即可；集群内也可填 http://headlamp.kube-system.svc.cluster.local"
                    value={contextServerURL}
                    onChange={e => setContextServerURL(e.target.value)}
                  />
                </Grid>
                <Grid item xs={12}>
                  <TextField
                    fullWidth
                    size="small"
                    multiline
                    minRows={6}
                    label={
                      artifactType === 'custom'
                        ? 'Dockerfile 内容（必填）'
                        : 'Dockerfile（留空使用下方自动生成版本；填入后可自由添加 RUN 指令）'
                    }
                    placeholder={generatedDockerfile}
                    value={customDockerfile}
                    onChange={e => setCustomDockerfile(e.target.value)}
                    InputProps={{ sx: { fontFamily: 'monospace', fontSize: 13 } }}
                  />
                </Grid>
              </Grid>
            </Stack>
          )}
        </CardContent>
      </Card>

      {/* 3. 执行模式与发版部署 */}
      <Card variant="outlined">
        <CardContent>
          <Typography variant="h6" gutterBottom>
            3. 发布模式与 K8s 部署配置
          </Typography>

          <RadioGroup
            row
            value={mode}
            onChange={e => setMode(e.target.value as ExecutionMode)}
            sx={{ mb: 2 }}
          >
            <FormControlLabel
              value="build-only"
              control={<Radio />}
              label="仅构建镜像并推送至镜像仓库"
            />
            <FormControlLabel
              value="build-and-deploy"
              control={<Radio />}
              label="推送镜像仓库后直接部署 / 滚动发版到 K8s"
            />
          </RadioGroup>

          {mode === 'build-and-deploy' && (
            <Stack spacing={2}>
              {clusterNames.length === 0 && (
                <Alert severity="warning">
                  当前没有已接入的 Kubernetes 集群，请先在首页导入集群或选择「仅构建镜像并推送」。
                </Alert>
              )}
              <Grid container spacing={2}>
                <Grid item xs={12} md={4}>
                  <FormControl fullWidth size="small" required>
                    <InputLabel>目标 K8s 集群</InputLabel>
                    <Select
                      label="目标 K8s 集群"
                      value={deployCluster}
                      onChange={e => setDeployCluster(e.target.value)}
                    >
                      {clusterNames.map(c => (
                        <MenuItem key={c} value={c}>
                          {c}
                        </MenuItem>
                      ))}
                    </Select>
                  </FormControl>
                </Grid>
                <Grid item xs={12} md={4}>
                  {namespaces.length > 0 ? (
                    <FormControl fullWidth size="small" required>
                      <InputLabel>Namespace</InputLabel>
                      <Select
                        label="Namespace"
                        value={deployNamespace}
                        onChange={e => setDeployNamespace(e.target.value)}
                      >
                        {namespaces.map(ns => (
                          <MenuItem key={ns} value={ns}>
                            {ns}
                          </MenuItem>
                        ))}
                      </Select>
                    </FormControl>
                  ) : (
                    <TextField
                      fullWidth
                      size="small"
                      required
                      label="Namespace"
                      value={deployNamespace}
                      onChange={e => setDeployNamespace(e.target.value)}
                    />
                  )}
                </Grid>
                <Grid item xs={12} md={4}>
                  <TextField
                    fullWidth
                    size="small"
                    required
                    label="应用名称（Deployment / Service 名）"
                    value={appName}
                    onChange={e => setAppName(e.target.value)}
                    helperText="已有同名 Deployment 时将自动滚动更新"
                  />
                </Grid>
              </Grid>

              {existingDeployments.length > 0 && (
                <Box>
                  <Typography variant="caption" color="text.secondary" display="block" mb={0.5}>
                    快速选择当前 Namespace 已有 Deployment 进行滚动发版：
                  </Typography>
                  <Stack direction="row" spacing={0.75} flexWrap="wrap" useFlexGap>
                    {existingDeployments.slice(0, 12).map(dep => (
                      <Chip
                        key={dep.name}
                        size="small"
                        label={dep.name}
                        color={appName === dep.name ? 'primary' : 'default'}
                        variant={appName === dep.name ? 'filled' : 'outlined'}
                        onClick={() => handleSelectExistingDeployment(dep.name)}
                      />
                    ))}
                  </Stack>
                </Box>
              )}

              <Grid container spacing={2}>
                <Grid item xs={6} md={2}>
                  <TextField
                    fullWidth
                    size="small"
                    type="number"
                    label="副本数"
                    value={replicas}
                    onChange={e => setReplicas(Number(e.target.value))}
                  />
                </Grid>
                <Grid item xs={6} md={2}>
                  <TextField
                    fullWidth
                    size="small"
                    type="number"
                    label="容器端口"
                    value={containerPort}
                    onChange={e => setContainerPort(Number(e.target.value))}
                  />
                </Grid>
                <Grid item xs={12} md={2.5}>
                  <FormControl fullWidth size="small">
                    <InputLabel>拉取策略</InputLabel>
                    <Select
                      label="拉取策略"
                      value={imagePullPolicy}
                      onChange={e => setImagePullPolicy(e.target.value)}
                    >
                      <MenuItem value="Always">Always</MenuItem>
                      <MenuItem value="IfNotPresent">IfNotPresent</MenuItem>
                    </Select>
                  </FormControl>
                </Grid>
                <Grid item xs={6} md={2.5}>
                  <TextField
                    fullWidth
                    size="small"
                    label="ImagePullSecret（可选）"
                    placeholder="自动生成 <app>-regcred"
                    value={imagePullSecretName}
                    onChange={e => setImagePullSecretName(e.target.value)}
                  />
                </Grid>
                <Grid item xs={6} md={3}>
                  <FormControlLabel
                    control={
                      <Checkbox
                        checked={createPullSecret}
                        onChange={e => setCreatePullSecret(e.target.checked)}
                      />
                    }
                    label="自动创建/更新拉取密钥"
                  />
                </Grid>
              </Grid>

              <Grid container spacing={2}>
                <Grid item xs={6} md={3}>
                  <TextField
                    fullWidth
                    size="small"
                    label="CPU Request"
                    value={cpuRequest}
                    onChange={e => setCpuRequest(e.target.value)}
                  />
                </Grid>
                <Grid item xs={6} md={3}>
                  <TextField
                    fullWidth
                    size="small"
                    label="CPU Limit"
                    value={cpuLimit}
                    onChange={e => setCpuLimit(e.target.value)}
                  />
                </Grid>
                <Grid item xs={6} md={3}>
                  <TextField
                    fullWidth
                    size="small"
                    label="Memory Request"
                    value={memoryRequest}
                    onChange={e => setMemoryRequest(e.target.value)}
                  />
                </Grid>
                <Grid item xs={6} md={3}>
                  <TextField
                    fullWidth
                    size="small"
                    label="Memory Limit"
                    value={memoryLimit}
                    onChange={e => setMemoryLimit(e.target.value)}
                  />
                </Grid>
              </Grid>

              <Box>
                <Stack direction="row" justifyContent="space-between" alignItems="center" mb={1}>
                  <Typography variant="subtitle2">容器环境变量（可选）</Typography>
                  <Button
                    size="small"
                    startIcon={<Icon icon="mdi:plus" />}
                    onClick={() => setDeployEnv([...deployEnv, { name: '', value: '' }])}
                  >
                    添加环境变量
                  </Button>
                </Stack>
                <Stack spacing={1}>
                  {deployEnv.map((env, idx) => (
                    <Stack key={idx} direction="row" spacing={1} alignItems="center">
                      <TextField
                        size="small"
                        label="KEY"
                        value={env.name}
                        onChange={e => {
                          const next = [...deployEnv];
                          next[idx] = { ...next[idx], name: e.target.value };
                          setDeployEnv(next);
                        }}
                      />
                      <TextField
                        size="small"
                        fullWidth
                        label="VALUE"
                        value={env.value}
                        onChange={e => {
                          const next = [...deployEnv];
                          next[idx] = { ...next[idx], value: e.target.value };
                          setDeployEnv(next);
                        }}
                      />
                      <IconButton
                        size="small"
                        color="error"
                        onClick={() => setDeployEnv(deployEnv.filter((_, i) => i !== idx))}
                      >
                        <Icon icon="mdi:close" />
                      </IconButton>
                    </Stack>
                  ))}
                </Stack>
              </Box>

              <Divider />

              <Grid container spacing={2} alignItems="center">
                <Grid item xs={12} md={3}>
                  <FormControlLabel
                    control={
                      <Checkbox
                        checked={createService}
                        onChange={e => setCreateService(e.target.checked)}
                      />
                    }
                    label="同时创建/更新 Service"
                  />
                </Grid>
                {createService && (
                  <>
                    <Grid item xs={6} md={3}>
                      <FormControl fullWidth size="small">
                        <InputLabel>Service 类型</InputLabel>
                        <Select
                          label="Service 类型"
                          value={serviceType}
                          onChange={e => setServiceType(e.target.value as 'ClusterIP' | 'NodePort')}
                        >
                          <MenuItem value="ClusterIP">ClusterIP</MenuItem>
                          <MenuItem value="NodePort">NodePort</MenuItem>
                        </Select>
                      </FormControl>
                    </Grid>
                    <Grid item xs={6} md={3}>
                      <TextField
                        fullWidth
                        size="small"
                        type="number"
                        label="Service 端口"
                        value={servicePort}
                        onChange={e => setServicePort(Number(e.target.value))}
                      />
                    </Grid>
                    {serviceType === 'NodePort' && (
                      <Grid item xs={12} md={3}>
                        <TextField
                          fullWidth
                          size="small"
                          type="number"
                          label="NodePort（留空自动分配）"
                          value={nodePort}
                          onChange={e => setNodePort(e.target.value)}
                        />
                      </Grid>
                    )}
                  </>
                )}
              </Grid>
            </Stack>
          )}

          <Box mt={3} display="flex" justifyContent="flex-end">
            <Button
              variant="contained"
              size="large"
              disabled={submitting || config.registries.length === 0}
              onClick={handleSubmit}
              startIcon={
                submitting ? (
                  <CircularProgress size={18} color="inherit" />
                ) : (
                  <Icon icon="mdi:rocket-launch-outline" />
                )
              }
            >
              {submitting
                ? '正在提交任务...'
                : mode === 'build-and-deploy'
                ? '开始构建并部署到 K8s'
                : '开始构建并推送镜像'}
            </Button>
          </Box>
        </CardContent>
      </Card>
    </Stack>
  );
}
