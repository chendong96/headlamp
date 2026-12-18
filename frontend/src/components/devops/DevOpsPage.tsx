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
import Badge from '@mui/material/Badge';
import Box from '@mui/material/Box';
import CircularProgress from '@mui/material/CircularProgress';
import Tab from '@mui/material/Tab';
import Tabs from '@mui/material/Tabs';
import React, { useCallback, useEffect, useMemo, useState } from 'react';
import { useCluster, useClustersConf } from '../../lib/k8s';
import { PageGrid } from '../common/Resource';
import SectionBox from '../common/SectionBox';
import BuildReleaseForm from './BuildReleaseForm';
import { DevOpsConfigView, getDevOpsConfig, listTasks, TaskRecord } from './devopsApi';
import RegistryManager from './RegistryManager';
import TaskListPanel from './TaskListPanel';

export default function DevOpsPage() {
  const currentCluster = useCluster();
  const clustersConf = useClustersConf();
  const clusterNames = useMemo(() => Object.keys(clustersConf || {}), [clustersConf]);

  const [tab, setTab] = useState(0);
  const [config, setConfig] = useState<DevOpsConfigView | null>(null);
  const [tasks, setTasks] = useState<TaskRecord[]>([]);
  const [selectedTaskId, setSelectedTaskId] = useState<string | null>(null);
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState<string | null>(null);

  const loadConfig = useCallback(async () => {
    const view = await getDevOpsConfig();
    setConfig(view);
  }, []);

  const loadTasks = useCallback(async () => {
    const list = await listTasks();
    setTasks(list);
  }, []);

  useEffect(() => {
    let active = true;
    Promise.all([getDevOpsConfig(), listTasks()])
      .then(([view, taskList]) => {
        if (!active) {
          return;
        }
        setConfig(view);
        setTasks(taskList);
        if (taskList.length > 0) {
          setSelectedTaskId(prev => prev || taskList[0].id);
        }
      })
      .catch(err => {
        if (active) {
          setError(err instanceof Error ? err.message : String(err));
        }
      })
      .finally(() => {
        if (active) {
          setLoading(false);
        }
      });

    return () => {
      active = false;
    };
  }, []);

  const runningCount = useMemo(
    () => tasks.filter(t => t.status === 'pending' || t.status === 'running').length,
    [tasks]
  );

  // Poll tasks every 2s whenever any build or release task is active.
  useEffect(() => {
    if (runningCount === 0) {
      return;
    }
    const timer = window.setInterval(() => {
      loadTasks().catch(() => {});
    }, 2000);
    return () => window.clearInterval(timer);
  }, [runningCount, loadTasks]);

  const handleTaskCreated = (task: TaskRecord) => {
    setTasks(prev => [task, ...prev.filter(item => item.id !== task.id)]);
    setSelectedTaskId(task.id);
    setTab(1);
  };

  return (
    <PageGrid>
      <SectionBox title="DevOps 镜像构建与发版" py={2}>
        {error && (
          <Alert severity="error" sx={{ mb: 2 }} onClose={() => setError(null)}>
            {error}
          </Alert>
        )}

        <Box sx={{ borderBottom: 1, borderColor: 'divider', mb: 3 }}>
          <Tabs value={tab} onChange={(_, v) => setTab(v)}>
            <Tab
              icon={<Icon icon="mdi:package-variant-closed" width={18} />}
              iconPosition="start"
              label="打包与发版"
            />
            <Tab
              icon={
                <Badge badgeContent={runningCount} color="primary">
                  <Icon icon="mdi:console-line" width={18} />
                </Badge>
              }
              iconPosition="start"
              label="任务与日志"
            />
            <Tab
              icon={<Icon icon="mdi:database-cog-outline" width={18} />}
              iconPosition="start"
              label="仓库与基础镜像"
            />
          </Tabs>
        </Box>

        {loading || !config ? (
          <Box display="flex" justifyContent="center" py={6}>
            <CircularProgress />
          </Box>
        ) : (
          <>
            {tab === 0 && (
              <BuildReleaseForm
                config={config}
                clusterNames={clusterNames}
                defaultCluster={currentCluster}
                onGoToRegistries={() => setTab(2)}
                onConfigUpdated={loadConfig}
                onTaskCreated={handleTaskCreated}
              />
            )}
            {tab === 1 && (
              <TaskListPanel
                tasks={tasks}
                selectedTaskId={selectedTaskId}
                onSelectTask={setSelectedTaskId}
                onRefresh={() => {
                  loadTasks().catch(() => {});
                }}
              />
            )}
            {tab === 2 && <RegistryManager config={config} onRefresh={loadConfig} />}
          </>
        )}
      </SectionBox>
    </PageGrid>
  );
}
