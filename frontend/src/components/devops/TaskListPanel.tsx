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
import Box from '@mui/material/Box';
import Button from '@mui/material/Button';
import Card from '@mui/material/Card';
import CardContent from '@mui/material/CardContent';
import Chip from '@mui/material/Chip';
import Divider from '@mui/material/Divider';
import Grid from '@mui/material/Grid';
import Stack from '@mui/material/Stack';
import Typography from '@mui/material/Typography';
import React from 'react';
import { TaskRecord, TaskStatus } from './devopsApi';

interface TaskListPanelProps {
  tasks: TaskRecord[];
  selectedTaskId: string | null;
  onSelectTask: (id: string) => void;
  onRefresh: () => void;
}

function statusChip(status: TaskStatus) {
  switch (status) {
    case 'succeeded':
      return <Chip size="small" label="成功" color="success" />;
    case 'failed':
      return <Chip size="small" label="失败" color="error" />;
    case 'running':
      return <Chip size="small" label="执行中" color="info" />;
    default:
      return <Chip size="small" label="排队中" color="default" />;
  }
}

export default function TaskListPanel({
  tasks,
  selectedTaskId,
  onSelectTask,
  onRefresh,
}: TaskListPanelProps) {
  const activeTask = tasks.find(t => t.id === selectedTaskId) || tasks[0] || null;
  const activeLogs = activeTask?.logs ?? [];

  return (
    <Grid container spacing={2}>
      <Grid item xs={12} md={4}>
        <Card variant="outlined">
          <CardContent>
            <Stack direction="row" justifyContent="space-between" alignItems="center" mb={1.5}>
              <Typography variant="h6">构建与发版记录（{tasks.length}）</Typography>
              <Button size="small" startIcon={<Icon icon="mdi:refresh" />} onClick={onRefresh}>
                刷新
              </Button>
            </Stack>
            {tasks.length === 0 ? (
              <Typography variant="body2" color="text.secondary">
                还没有执行过打包或发版任务。
              </Typography>
            ) : (
              <Stack spacing={1} sx={{ maxHeight: 540, overflow: 'auto' }}>
                {tasks.map(task => {
                  const isSelected = activeTask?.id === task.id;
                  return (
                    <Box
                      key={task.id}
                      onClick={() => onSelectTask(task.id)}
                      sx={{
                        p: 1.5,
                        borderRadius: 1,
                        border: 1,
                        borderColor: isSelected ? 'primary.main' : 'divider',
                        bgcolor: isSelected ? 'action.selected' : 'background.paper',
                        cursor: 'pointer',
                      }}
                    >
                      <Stack direction="row" justifyContent="space-between" alignItems="center">
                        <Typography variant="subtitle2" noWrap sx={{ maxWidth: '68%' }}>
                          {task.appName || task.targetImage.split('/').pop()}
                        </Typography>
                        {statusChip(task.status)}
                      </Stack>
                      <Typography
                        variant="caption"
                        color="text.secondary"
                        display="block"
                        noWrap
                        sx={{ fontFamily: 'monospace', mt: 0.5 }}
                      >
                        {task.targetImage}
                      </Typography>
                      <Stack direction="row" spacing={0.5} mt={0.75} flexWrap="wrap">
                        <Chip
                          size="small"
                          variant="outlined"
                          label={task.engine === 'oci' ? 'OCI' : 'Kaniko'}
                        />
                        <Chip
                          size="small"
                          variant="outlined"
                          label={task.mode === 'build-and-deploy' ? '推送并部署' : '仅推送镜像'}
                        />
                        <Typography variant="caption" color="text.secondary" sx={{ ml: 'auto' }}>
                          {new Date(task.createdAt).toLocaleTimeString()}
                        </Typography>
                      </Stack>
                    </Box>
                  );
                })}
              </Stack>
            )}
          </CardContent>
        </Card>
      </Grid>

      <Grid item xs={12} md={8}>
        <Card variant="outlined">
          <CardContent>
            {!activeTask ? (
              <Typography variant="body2" color="text.secondary">
                请选择左侧任务查看详细信息与构建日志。
              </Typography>
            ) : (
              <Stack spacing={2}>
                <Stack direction="row" justifyContent="space-between" alignItems="center">
                  <Box>
                    <Typography variant="h6">任务详情 · {activeTask.id}</Typography>
                    <Typography variant="body2" color="text.secondary">
                      产物：{activeTask.artifactName || '自定义 Dockerfile'} | 基础镜像：
                      {activeTask.baseImage || '-'}
                    </Typography>
                  </Box>
                  {statusChip(activeTask.status)}
                </Stack>

                <Divider />

                <Grid container spacing={1.5}>
                  <Grid item xs={12} sm={6}>
                    <Typography variant="caption" color="text.secondary">
                      目标镜像
                    </Typography>
                    <Typography
                      variant="body2"
                      sx={{ fontFamily: 'monospace', wordBreak: 'break-all' }}
                    >
                      {activeTask.targetImage}
                    </Typography>
                  </Grid>
                  <Grid item xs={12} sm={6}>
                    <Typography variant="caption" color="text.secondary">
                      阶段 / Digest
                    </Typography>
                    <Typography
                      variant="body2"
                      sx={{ fontFamily: 'monospace', wordBreak: 'break-all' }}
                    >
                      {activeTask.step}
                      {activeTask.imageDigest ? ` · ${activeTask.imageDigest.slice(0, 19)}` : ''}
                    </Typography>
                  </Grid>
                  {activeTask.kanikoJobName && (
                    <Grid item xs={12} sm={6}>
                      <Typography variant="caption" color="text.secondary">
                        Kaniko Job
                      </Typography>
                      <Typography variant="body2" sx={{ fontFamily: 'monospace' }}>
                        {activeTask.kanikoJobName}
                      </Typography>
                    </Grid>
                  )}
                  {activeTask.deploymentName && (
                    <Grid item xs={12} sm={6}>
                      <Typography variant="caption" color="text.secondary">
                        部署结果
                      </Typography>
                      <Typography variant="body2">
                        集群 {activeTask.cluster} / {activeTask.namespace} · Deployment:{' '}
                        {activeTask.deploymentName}
                        {activeTask.serviceName ? ` · Service: ${activeTask.serviceName}` : ''}
                      </Typography>
                    </Grid>
                  )}
                </Grid>

                {activeTask.error && <Alert severity="error">{activeTask.error}</Alert>}

                <Box>
                  <Typography variant="subtitle2" gutterBottom>
                    实时执行日志
                  </Typography>
                  <Box
                    component="pre"
                    sx={{
                      m: 0,
                      p: 2,
                      borderRadius: 1,
                      bgcolor: '#0f172a',
                      color: '#e2e8f0',
                      fontFamily: 'monospace',
                      fontSize: 12.5,
                      lineHeight: 1.6,
                      minHeight: 280,
                      maxHeight: 460,
                      overflow: 'auto',
                      whiteSpace: 'pre-wrap',
                      wordBreak: 'break-word',
                    }}
                  >
                    {activeLogs.length > 0 ? activeLogs.join('\n') : '等待执行日志输出...'}
                  </Box>
                </Box>
              </Stack>
            )}
          </CardContent>
        </Card>
      </Grid>
    </Grid>
  );
}
