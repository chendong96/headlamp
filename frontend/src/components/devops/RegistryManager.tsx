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
import Dialog from '@mui/material/Dialog';
import DialogActions from '@mui/material/DialogActions';
import DialogContent from '@mui/material/DialogContent';
import DialogTitle from '@mui/material/DialogTitle';
import Divider from '@mui/material/Divider';
import FormControl from '@mui/material/FormControl';
import FormControlLabel from '@mui/material/FormControlLabel';
import Grid from '@mui/material/Grid';
import IconButton from '@mui/material/IconButton';
import InputLabel from '@mui/material/InputLabel';
import MenuItem from '@mui/material/MenuItem';
import Select from '@mui/material/Select';
import Stack from '@mui/material/Stack';
import Table from '@mui/material/Table';
import TableBody from '@mui/material/TableBody';
import TableCell from '@mui/material/TableCell';
import TableHead from '@mui/material/TableHead';
import TableRow from '@mui/material/TableRow';
import TextField from '@mui/material/TextField';
import Typography from '@mui/material/Typography';
import React, { useEffect, useMemo, useState } from 'react';
import PasswordForm from '../common/PasswordForm';
import {
  addBaseImage,
  BaseImagePreset,
  deleteBaseImage,
  deleteRegistry,
  DevOpsConfigView,
  extractRegistryHost,
  listRepositories,
  listTags,
  RegistryConfig,
  RegistryType,
  testRegistry,
  updateDevOpsSettings,
  upsertRegistry,
} from './devopsApi';

interface RegistryManagerProps {
  config: DevOpsConfigView;
  onRefresh: () => Promise<void>;
}

const emptyRegistryForm: Partial<RegistryConfig> = {
  name: '',
  url: '',
  type: 'harbor',
  username: '',
  password: '',
  plainHTTP: false,
  insecureSkipTLS: false,
  caCertPEM: '',
};

const emptyBaseImageForm: Partial<BaseImagePreset> = {
  name: '',
  image: '',
  artifactType: 'jar',
  defaultPort: 8080,
  description: '',
};

export default function RegistryManager({ config, onRefresh }: RegistryManagerProps) {
  const [notice, setNotice] = useState<{ severity: 'success' | 'error'; text: string } | null>(
    null
  );
  const [testingId, setTestingId] = useState<string | null>(null);

  const [regDialogOpen, setRegDialogOpen] = useState(false);
  const [regForm, setRegForm] = useState<Partial<RegistryConfig>>(emptyRegistryForm);
  const [savingReg, setSavingReg] = useState(false);

  const [imgDialogOpen, setImgDialogOpen] = useState(false);
  const [imgForm, setImgForm] = useState<Partial<BaseImagePreset>>(emptyBaseImageForm);
  const [savingImg, setSavingImg] = useState(false);

  const [browseRegId, setBrowseRegId] = useState<string>(config.registries[0]?.id || '');
  const [repoFilter, setRepoFilter] = useState('');
  const [repos, setRepos] = useState<string[]>([]);
  const [loadingRepos, setLoadingRepos] = useState(false);
  const [selectedRepo, setSelectedRepo] = useState('');
  const [tags, setTags] = useState<string[]>([]);
  const [loadingTags, setLoadingTags] = useState(false);

  const [defaultKanikoImage, setDefaultKanikoImage] = useState(config.defaultKanikoImage || '');
  const [defaultHelperImage, setDefaultHelperImage] = useState(config.defaultHelperImage || '');
  const [defaultBuildNamespace, setDefaultBuildNamespace] = useState(
    config.defaultBuildNamespace || 'default'
  );
  const [defaultBuildServiceAccount, setDefaultBuildServiceAccount] = useState(
    config.defaultBuildServiceAccount || ''
  );
  const [contextServerURL, setContextServerURL] = useState(config.contextServerURL || '');
  const [savingSettings, setSavingSettings] = useState(false);

  useEffect(() => {
    setDefaultKanikoImage(config.defaultKanikoImage || '');
    setDefaultHelperImage(config.defaultHelperImage || '');
    setDefaultBuildNamespace(config.defaultBuildNamespace || 'default');
    setDefaultBuildServiceAccount(config.defaultBuildServiceAccount || '');
    setContextServerURL(config.contextServerURL || '');
  }, [
    config.defaultKanikoImage,
    config.defaultHelperImage,
    config.defaultBuildNamespace,
    config.defaultBuildServiceAccount,
    config.contextServerURL,
  ]);

  const presetImageOptions = useMemo(
    () => Array.from(new Set(config.baseImages.map(b => b.image).filter(Boolean))),
    [config.baseImages]
  );

  const activeBrowseReg = config.registries.find(r => r.id === browseRegId) || config.registries[0];

  const handleOpenAddRegistry = () => {
    setRegForm({ ...emptyRegistryForm });
    setRegDialogOpen(true);
  };

  const handleOpenEditRegistry = (reg: RegistryConfig) => {
    setRegForm({ ...reg, password: '' });
    setRegDialogOpen(true);
  };

  const handleSaveRegistry = async () => {
    setSavingReg(true);
    setNotice(null);
    try {
      await upsertRegistry(regForm);
      setRegDialogOpen(false);
      await onRefresh();
      setNotice({ severity: 'success', text: '镜像仓库配置已保存' });
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingReg(false);
    }
  };

  const handleDeleteRegistry = async (id: string) => {
    setNotice(null);
    try {
      await deleteRegistry(id);
      await onRefresh();
      setNotice({ severity: 'success', text: '已删除镜像仓库' });
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleTestRegistry = async (id: string) => {
    setTestingId(id);
    setNotice(null);
    try {
      const res = await testRegistry(id);
      setNotice({ severity: 'success', text: res.message || '连接成功' });
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setTestingId(null);
    }
  };

  const handleLoadRepos = async () => {
    const targetId = activeBrowseReg?.id;
    if (!targetId) {
      return;
    }
    setLoadingRepos(true);
    setSelectedRepo('');
    setTags([]);
    setNotice(null);
    try {
      const res = await listRepositories(targetId, repoFilter);
      setRepos(res.repositories || []);
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setLoadingRepos(false);
    }
  };

  const handleSelectRepo = async (repo: string) => {
    const targetId = activeBrowseReg?.id;
    if (!targetId) {
      return;
    }
    setSelectedRepo(repo);
    setLoadingTags(true);
    setNotice(null);
    try {
      const res = await listTags(targetId, repo);
      setTags(res.tags || []);
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setLoadingTags(false);
    }
  };

  const handlePinFromBrowser = (repo: string, tag: string) => {
    if (!activeBrowseReg) {
      return;
    }
    const host = extractRegistryHost(activeBrowseReg.url);
    const fullImage = `${host}/${repo}:${tag}`;
    const lower = repo.toLowerCase();
    const guessedType: 'jar' | 'frontend' | 'any' =
      lower.includes('nginx') || lower.includes('caddy') || lower.includes('httpd')
        ? 'frontend'
        : lower.includes('jdk') ||
          lower.includes('jre') ||
          lower.includes('temurin') ||
          lower.includes('java')
        ? 'jar'
        : 'any';
    setImgForm({
      name: `${repo.split('/').pop()}:${tag}`,
      image: fullImage,
      artifactType: guessedType,
      registryId: activeBrowseReg.id,
      defaultPort: guessedType === 'frontend' ? 80 : 8080,
      description: `来自 ${activeBrowseReg.name}`,
    });
    setImgDialogOpen(true);
  };

  const handleSaveBaseImage = async () => {
    setSavingImg(true);
    setNotice(null);
    try {
      await addBaseImage(imgForm);
      setImgDialogOpen(false);
      await onRefresh();
      setNotice({ severity: 'success', text: '基础镜像已收藏' });
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingImg(false);
    }
  };

  const handleDeleteBaseImage = async (id: string) => {
    setNotice(null);
    try {
      await deleteBaseImage(id);
      await onRefresh();
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    }
  };

  const handleSaveKanikoSettings = async () => {
    setSavingSettings(true);
    setNotice(null);
    try {
      await updateDevOpsSettings({
        defaultKanikoImage: defaultKanikoImage.trim(),
        defaultHelperImage: defaultHelperImage.trim(),
        defaultBuildNamespace: defaultBuildNamespace.trim() || 'default',
        defaultBuildServiceAccount: defaultBuildServiceAccount.trim(),
        contextServerURL: contextServerURL.trim(),
      });
      await onRefresh();
      setNotice({ severity: 'success', text: 'Kaniko 构建默认设置已保存' });
    } catch (err) {
      setNotice({ severity: 'error', text: err instanceof Error ? err.message : String(err) });
    } finally {
      setSavingSettings(false);
    }
  };

  return (
    <Stack spacing={3}>
      {notice && (
        <Alert severity={notice.severity} onClose={() => setNotice(null)}>
          {notice.text}
        </Alert>
      )}

      <Card variant="outlined">
        <CardContent>
          <Stack direction="row" justifyContent="space-between" alignItems="center" mb={2}>
            <Box>
              <Typography variant="h6">私有镜像仓库（Harbor / Registry v2）</Typography>
              <Typography variant="body2" color="text.secondary">
                支持后端启动配置预置（只读）以及页面动态维护。内网自签证书可勾选跳过 TLS 校验或粘贴
                CA 证书。
              </Typography>
            </Box>
            <Button
              variant="contained"
              startIcon={<Icon icon="mdi:plus" />}
              onClick={handleOpenAddRegistry}
            >
              添加镜像仓库
            </Button>
          </Stack>

          {config.registries.length === 0 ? (
            <Alert severity="info">
              尚未配置任何镜像仓库，请点击右上角「添加镜像仓库」接入内网 Harbor 或 Docker Registry。
            </Alert>
          ) : (
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>名称</TableCell>
                  <TableCell>地址</TableCell>
                  <TableCell>类型</TableCell>
                  <TableCell>认证 / TLS</TableCell>
                  <TableCell align="right">操作</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {config.registries.map(reg => (
                  <TableRow key={reg.id}>
                    <TableCell>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <Typography variant="body2" fontWeight={600}>
                          {reg.name}
                        </Typography>
                        {reg.readOnly && <Chip size="small" label="预置" color="info" />}
                      </Stack>
                    </TableCell>
                    <TableCell>{reg.url}</TableCell>
                    <TableCell>
                      <Chip
                        size="small"
                        variant="outlined"
                        label={reg.type === 'harbor' ? 'Harbor' : 'Registry v2'}
                      />
                    </TableCell>
                    <TableCell>
                      <Stack direction="row" spacing={0.5} flexWrap="wrap">
                        {reg.username ? (
                          <Chip size="small" label={`用户: ${reg.username}`} />
                        ) : (
                          <Chip size="small" variant="outlined" label="匿名" />
                        )}
                        {reg.plainHTTP && <Chip size="small" label="HTTP" color="warning" />}
                        {reg.insecureSkipTLS && (
                          <Chip size="small" label="跳过TLS校验" color="warning" />
                        )}
                      </Stack>
                    </TableCell>
                    <TableCell align="right">
                      <Stack direction="row" spacing={0.5} justifyContent="flex-end">
                        <Button
                          size="small"
                          variant="outlined"
                          disabled={testingId === reg.id}
                          onClick={() => handleTestRegistry(reg.id)}
                        >
                          {testingId === reg.id ? '检测中...' : '测连通性'}
                        </Button>
                        {!reg.readOnly && (
                          <>
                            <IconButton
                              size="small"
                              aria-label="编辑仓库"
                              onClick={() => handleOpenEditRegistry(reg)}
                            >
                              <Icon icon="mdi:pencil-outline" />
                            </IconButton>
                            <IconButton
                              size="small"
                              color="error"
                              aria-label="删除仓库"
                              onClick={() => handleDeleteRegistry(reg.id)}
                            >
                              <Icon icon="mdi:delete-outline" />
                            </IconButton>
                          </>
                        )}
                      </Stack>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card variant="outlined">
        <CardContent>
          <Stack direction="row" justifyContent="space-between" alignItems="center" mb={2}>
            <Box>
              <Typography variant="h6">预设基础镜像清单</Typography>
              <Typography variant="body2" color="text.secondary">
                打包时可直接从下拉列表选择，也可从下方 Harbor 浏览器一键收藏。
              </Typography>
            </Box>
            <Button
              variant="outlined"
              startIcon={<Icon icon="mdi:plus" />}
              onClick={() => {
                setImgForm({ ...emptyBaseImageForm, registryId: config.registries[0]?.id || '' });
                setImgDialogOpen(true);
              }}
            >
              手动添加基础镜像
            </Button>
          </Stack>

          {config.baseImages.length === 0 ? (
            <Typography variant="body2" color="text.secondary">
              暂无基础镜像，可手动添加或从下方在线仓库浏览后收藏。
            </Typography>
          ) : (
            <Table size="small">
              <TableHead>
                <TableRow>
                  <TableCell>名称</TableCell>
                  <TableCell>镜像地址</TableCell>
                  <TableCell>适用类型</TableCell>
                  <TableCell>默认端口</TableCell>
                  <TableCell align="right">操作</TableCell>
                </TableRow>
              </TableHead>
              <TableBody>
                {config.baseImages.map(img => (
                  <TableRow key={img.id}>
                    <TableCell>
                      <Stack direction="row" spacing={1} alignItems="center">
                        <Typography variant="body2" fontWeight={600}>
                          {img.name}
                        </Typography>
                        {img.readOnly && <Chip size="small" label="预置" color="info" />}
                      </Stack>
                    </TableCell>
                    <TableCell sx={{ fontFamily: 'monospace', fontSize: 13 }}>
                      {img.image}
                    </TableCell>
                    <TableCell>
                      <Chip
                        size="small"
                        label={
                          img.artifactType === 'jar'
                            ? 'Java JAR'
                            : img.artifactType === 'frontend'
                            ? '前端静态'
                            : '通用'
                        }
                      />
                    </TableCell>
                    <TableCell>{img.defaultPort || '-'}</TableCell>
                    <TableCell align="right">
                      {!img.readOnly && (
                        <IconButton
                          size="small"
                          color="error"
                          aria-label="删除基础镜像"
                          onClick={() => handleDeleteBaseImage(img.id)}
                        >
                          <Icon icon="mdi:delete-outline" />
                        </IconButton>
                      )}
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )}
        </CardContent>
      </Card>

      <Card variant="outlined">
        <CardContent>
          <Stack direction="row" justifyContent="space-between" alignItems="center" mb={2}>
            <Box>
              <Typography variant="h6">Kaniko 构建默认设置</Typography>
              <Typography variant="body2" color="text.secondary">
                配置内网 Kaniko Executor 与大包辅助镜像默认值，保存后新建任务将自动填充。
                大包辅助镜像留空时将自动复用当前任务的基础镜像，不会尝试拉取公网镜像。
              </Typography>
            </Box>
            <Button
              variant="contained"
              disabled={savingSettings}
              startIcon={
                savingSettings ? <CircularProgress size={16} /> : <Icon icon="mdi:content-save" />
              }
              onClick={handleSaveKanikoSettings}
            >
              {savingSettings ? '保存中...' : '保存默认设置'}
            </Button>
          </Stack>

          <Grid container spacing={2}>
            <Grid item xs={12} md={6}>
              <Autocomplete
                freeSolo
                size="small"
                options={presetImageOptions}
                value={defaultKanikoImage}
                inputValue={defaultKanikoImage}
                onChange={(_, val) => setDefaultKanikoImage(typeof val === 'string' ? val : '')}
                onInputChange={(_, val) => setDefaultKanikoImage(val)}
                renderInput={params => (
                  <TextField
                    {...params}
                    label="默认内网 Kaniko Executor 镜像"
                    placeholder="例如：harbor.internal/cicd/executor:v1.23.2"
                  />
                )}
              />
            </Grid>
            <Grid item xs={12} md={6}>
              <Autocomplete
                freeSolo
                size="small"
                options={presetImageOptions}
                value={defaultHelperImage}
                inputValue={defaultHelperImage}
                onChange={(_, val) => setDefaultHelperImage(typeof val === 'string' ? val : '')}
                onInputChange={(_, val) => setDefaultHelperImage(val)}
                renderInput={params => (
                  <TextField
                    {...params}
                    label="默认大包辅助镜像（可选，留空自动复用基础镜像）"
                    placeholder="留空自动复用基础镜像；或选择/填写内网 busybox 镜像"
                  />
                )}
              />
            </Grid>
            <Grid item xs={12} md={4}>
              <TextField
                fullWidth
                size="small"
                label="默认构建 Namespace"
                value={defaultBuildNamespace}
                onChange={e => setDefaultBuildNamespace(e.target.value)}
              />
            </Grid>
            <Grid item xs={12} md={4}>
              <TextField
                fullWidth
                size="small"
                label="默认构建 ServiceAccount（可选）"
                value={defaultBuildServiceAccount}
                onChange={e => setDefaultBuildServiceAccount(e.target.value)}
              />
            </Grid>
            <Grid item xs={12} md={4}>
              <TextField
                fullWidth
                size="small"
                label="默认集群内 Headlamp Context URL（可选）"
                placeholder="留空即可；或填 http://headlamp.kube-system.svc.cluster.local"
                value={contextServerURL}
                onChange={e => setContextServerURL(e.target.value)}
              />
            </Grid>
          </Grid>
        </CardContent>
      </Card>

      {config.registries.length > 0 && (
        <Card variant="outlined">
          <CardContent>
            <Typography variant="h6" gutterBottom>
              Harbor / Registry 在线浏览与收藏
            </Typography>
            <Grid container spacing={2} alignItems="center" mb={2}>
              <Grid item xs={12} md={4}>
                <FormControl fullWidth size="small">
                  <InputLabel>选择镜像仓库</InputLabel>
                  <Select
                    label="选择镜像仓库"
                    value={activeBrowseReg?.id || ''}
                    onChange={e => {
                      setBrowseRegId(e.target.value);
                      setRepos([]);
                      setSelectedRepo('');
                      setTags([]);
                    }}
                  >
                    {config.registries.map(r => (
                      <MenuItem key={r.id} value={r.id}>
                        {r.name} ({r.url})
                      </MenuItem>
                    ))}
                  </Select>
                </FormControl>
              </Grid>
              <Grid item xs={12} md={5}>
                <TextField
                  fullWidth
                  size="small"
                  label="关键字筛选仓库（可选，如 jdk / nginx）"
                  value={repoFilter}
                  onChange={e => setRepoFilter(e.target.value)}
                />
              </Grid>
              <Grid item xs={12} md={3}>
                <Button
                  fullWidth
                  variant="contained"
                  onClick={handleLoadRepos}
                  disabled={loadingRepos}
                  startIcon={
                    loadingRepos ? <CircularProgress size={16} /> : <Icon icon="mdi:magnify" />
                  }
                >
                  查询仓库镜像
                </Button>
              </Grid>
            </Grid>

            <Grid container spacing={2}>
              <Grid item xs={12} md={6}>
                <Typography variant="subtitle2" gutterBottom>
                  镜像仓库列表（{repos.length}）
                </Typography>
                <Box
                  sx={{
                    border: 1,
                    borderColor: 'divider',
                    borderRadius: 1,
                    maxHeight: 240,
                    overflow: 'auto',
                    p: 1,
                  }}
                >
                  {repos.length === 0 ? (
                    <Typography variant="body2" color="text.secondary" sx={{ p: 1 }}>
                      点击「查询仓库镜像」拉取 Harbor / Registry 仓库列表
                    </Typography>
                  ) : (
                    <Stack spacing={0.5}>
                      {repos.map(repo => (
                        <Button
                          key={repo}
                          size="small"
                          variant={selectedRepo === repo ? 'contained' : 'text'}
                          onClick={() => handleSelectRepo(repo)}
                          sx={{ justifyContent: 'flex-start', textTransform: 'none' }}
                        >
                          {repo}
                        </Button>
                      ))}
                    </Stack>
                  )}
                </Box>
              </Grid>

              <Grid item xs={12} md={6}>
                <Typography variant="subtitle2" gutterBottom>
                  Tag 列表 {selectedRepo ? `(${selectedRepo})` : ''}
                </Typography>
                <Box
                  sx={{
                    border: 1,
                    borderColor: 'divider',
                    borderRadius: 1,
                    maxHeight: 240,
                    overflow: 'auto',
                    p: 1,
                  }}
                >
                  {loadingTags ? (
                    <Stack direction="row" spacing={1} alignItems="center" p={1}>
                      <CircularProgress size={16} />
                      <Typography variant="body2">加载 Tag 中...</Typography>
                    </Stack>
                  ) : tags.length === 0 ? (
                    <Typography variant="body2" color="text.secondary" sx={{ p: 1 }}>
                      选择左侧镜像仓库以查看可用 Tag
                    </Typography>
                  ) : (
                    <Stack spacing={1}>
                      {tags.map(tag => (
                        <Stack
                          key={tag}
                          direction="row"
                          justifyContent="space-between"
                          alignItems="center"
                          px={1}
                        >
                          <Typography variant="body2" sx={{ fontFamily: 'monospace' }}>
                            {tag}
                          </Typography>
                          <Button
                            size="small"
                            variant="outlined"
                            onClick={() => handlePinFromBrowser(selectedRepo, tag)}
                          >
                            收藏为基础镜像
                          </Button>
                        </Stack>
                      ))}
                    </Stack>
                  )}
                </Box>
              </Grid>
            </Grid>
          </CardContent>
        </Card>
      )}

      <Dialog open={regDialogOpen} onClose={() => setRegDialogOpen(false)} maxWidth="sm" fullWidth>
        <DialogTitle>{regForm.id ? '编辑镜像仓库' : '添加私有镜像仓库'}</DialogTitle>
        <DialogContent dividers>
          <Stack spacing={2} pt={1}>
            <TextField
              label="仓库名称"
              required
              size="small"
              placeholder="例如：内网 Harbor"
              value={regForm.name || ''}
              onChange={e => setRegForm({ ...regForm, name: e.target.value })}
            />
            <TextField
              label="仓库地址"
              required
              size="small"
              placeholder="例如：https://harbor.internal 或 http://10.0.0.10:5000"
              value={regForm.url || ''}
              onChange={e => setRegForm({ ...regForm, url: e.target.value })}
            />
            <FormControl size="small" fullWidth>
              <InputLabel>仓库类型</InputLabel>
              <Select
                label="仓库类型"
                value={regForm.type || 'harbor'}
                onChange={e => setRegForm({ ...regForm, type: e.target.value as RegistryType })}
              >
                <MenuItem value="harbor">Harbor（支持项目与仓库在线浏览）</MenuItem>
                <MenuItem value="registry">标准 Docker Registry / OCI v2</MenuItem>
              </Select>
            </FormControl>
            <Grid container spacing={2}>
              <Grid item xs={6}>
                <TextField
                  fullWidth
                  size="small"
                  label="用户名（可选）"
                  value={regForm.username || ''}
                  onChange={e => setRegForm({ ...regForm, username: e.target.value })}
                />
              </Grid>
              <Grid item xs={6}>
                <PasswordForm>
                  <TextField
                    fullWidth
                    size="small"
                    type="password"
                    label={regForm.hasPassword ? '密码（留空保持原密码）' : '密码（可选）'}
                    value={regForm.password || ''}
                    onChange={e => setRegForm({ ...regForm, password: e.target.value })}
                  />
                </PasswordForm>
              </Grid>
            </Grid>
            <Stack direction="row" spacing={2}>
              <FormControlLabel
                control={
                  <Checkbox
                    checked={!!regForm.plainHTTP}
                    onChange={e => setRegForm({ ...regForm, plainHTTP: e.target.checked })}
                  />
                }
                label="使用明文 HTTP"
              />
              <FormControlLabel
                control={
                  <Checkbox
                    checked={!!regForm.insecureSkipTLS}
                    onChange={e => setRegForm({ ...regForm, insecureSkipTLS: e.target.checked })}
                  />
                }
                label="跳过 HTTPS 证书校验（自签证书）"
              />
            </Stack>
            <Divider />
            <TextField
              label="自定义 CA 证书 PEM（可选）"
              size="small"
              multiline
              minRows={3}
              placeholder="-----BEGIN CERTIFICATE-----"
              value={regForm.caCertPEM || ''}
              onChange={e => setRegForm({ ...regForm, caCertPEM: e.target.value })}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setRegDialogOpen(false)}>取消</Button>
          <Button variant="contained" onClick={handleSaveRegistry} disabled={savingReg}>
            {savingReg ? '保存中...' : '保存'}
          </Button>
        </DialogActions>
      </Dialog>

      <Dialog open={imgDialogOpen} onClose={() => setImgDialogOpen(false)} maxWidth="sm" fullWidth>
        <DialogTitle>添加基础镜像预设</DialogTitle>
        <DialogContent dividers>
          <Stack spacing={2} pt={1}>
            <TextField
              label="显示名称"
              required
              size="small"
              placeholder="例如：Temurin JDK 17"
              value={imgForm.name || ''}
              onChange={e => setImgForm({ ...imgForm, name: e.target.value })}
            />
            <TextField
              label="完整镜像地址"
              required
              size="small"
              placeholder="例如：harbor.internal/library/eclipse-temurin:17-jre"
              value={imgForm.image || ''}
              onChange={e => setImgForm({ ...imgForm, image: e.target.value })}
            />
            <Grid container spacing={2}>
              <Grid item xs={6}>
                <FormControl fullWidth size="small">
                  <InputLabel>适用产物类型</InputLabel>
                  <Select
                    label="适用产物类型"
                    value={imgForm.artifactType || 'jar'}
                    onChange={e =>
                      setImgForm({
                        ...imgForm,
                        artifactType: e.target.value as 'jar' | 'frontend' | 'any',
                      })
                    }
                  >
                    <MenuItem value="jar">Java JAR</MenuItem>
                    <MenuItem value="frontend">前端静态 (Nginx)</MenuItem>
                    <MenuItem value="any">通用</MenuItem>
                  </Select>
                </FormControl>
              </Grid>
              <Grid item xs={6}>
                <TextField
                  fullWidth
                  size="small"
                  type="number"
                  label="默认容器端口"
                  value={imgForm.defaultPort ?? 8080}
                  onChange={e => setImgForm({ ...imgForm, defaultPort: Number(e.target.value) })}
                />
              </Grid>
            </Grid>
            {config.registries.length > 0 && (
              <FormControl fullWidth size="small">
                <InputLabel>关联源镜像仓库（可选）</InputLabel>
                <Select
                  label="关联源镜像仓库（可选）"
                  value={imgForm.registryId || ''}
                  onChange={e => setImgForm({ ...imgForm, registryId: e.target.value })}
                >
                  <MenuItem value="">自动按镜像域名匹配</MenuItem>
                  {config.registries.map(r => (
                    <MenuItem key={r.id} value={r.id}>
                      {r.name} ({r.url})
                    </MenuItem>
                  ))}
                </Select>
              </FormControl>
            )}
            <TextField
              label="备注说明（可选）"
              size="small"
              value={imgForm.description || ''}
              onChange={e => setImgForm({ ...imgForm, description: e.target.value })}
            />
          </Stack>
        </DialogContent>
        <DialogActions>
          <Button onClick={() => setImgDialogOpen(false)}>取消</Button>
          <Button variant="contained" onClick={handleSaveBaseImage} disabled={savingImg}>
            {savingImg ? '保存中...' : '保存'}
          </Button>
        </DialogActions>
      </Dialog>
    </Stack>
  );
}
