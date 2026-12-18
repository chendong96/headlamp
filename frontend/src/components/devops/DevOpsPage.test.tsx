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

import { ThemeProvider } from '@mui/material/styles';
import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import React from 'react';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { createMuiTheme } from '../../lib/themes';
import { TestContext } from '../../test';
import { lightTheme } from '../App/defaultAppThemes';
import * as devopsApi from './devopsApi';
import DevOpsPage from './DevOpsPage';

vi.mock('../../lib/k8s', async importOriginal => ({
  ...(await importOriginal<typeof import('../../lib/k8s')>()),
  useClustersConf: vi.fn(() => ({
    main: { name: 'main' },
  })),
}));

describe('DevOpsPage', () => {
  beforeEach(() => {
    vi.restoreAllMocks();
    vi.spyOn(devopsApi, 'getDevOpsConfig').mockResolvedValue({
      registries: [
        {
          id: 'reg-1',
          name: '内网 Harbor',
          url: 'https://harbor.internal',
          type: 'harbor',
          username: 'admin',
          hasPassword: true,
        },
      ],
      baseImages: [
        {
          id: 'img-1',
          name: 'Temurin JDK 17',
          image: 'harbor.internal/library/eclipse-temurin:17-jre',
          artifactType: 'jar',
          defaultPort: 8080,
          readOnly: true,
        },
      ],
      defaultKanikoImage: 'harbor.internal/kaniko/executor:v1.23.2',
      defaultHelperImage: '',
      defaultBuildNamespace: 'default',
      defaultBuildServiceAccount: '',
      maxUploadMB: 512,
    });
    vi.spyOn(devopsApi, 'updateDevOpsSettings').mockResolvedValue({
      registries: [
        {
          id: 'reg-1',
          name: '内网 Harbor',
          url: 'https://harbor.internal',
          type: 'harbor',
          username: 'admin',
          hasPassword: true,
        },
      ],
      baseImages: [
        {
          id: 'img-1',
          name: 'Temurin JDK 17',
          image: 'harbor.internal/library/eclipse-temurin:17-jre',
          artifactType: 'jar',
          defaultPort: 8080,
          readOnly: true,
        },
      ],
      defaultKanikoImage: 'harbor.internal/kaniko/executor:v1.23.2',
      defaultHelperImage: '',
      defaultBuildNamespace: 'default',
      defaultBuildServiceAccount: '',
      maxUploadMB: 512,
    });
    vi.spyOn(devopsApi, 'listTasks').mockResolvedValue([]);
    vi.spyOn(devopsApi, 'listProjects').mockResolvedValue({
      projects: ['cicd', 'library'],
      source: 'harbor',
    });
    vi.spyOn(devopsApi, 'listClusterNamespaces').mockResolvedValue(['default', 'prod']);
    vi.spyOn(devopsApi, 'listNamespaceDeployments').mockResolvedValue([]);
  });

  it('renders build/release form, supports switching engine and mode, and opens registry tab', async () => {
    render(
      <TestContext>
        <ThemeProvider theme={createMuiTheme(lightTheme)}>
          <DevOpsPage />
        </ThemeProvider>
      </TestContext>
    );

    expect(await screen.findByText('DevOps 镜像构建与发版')).toBeInTheDocument();
    expect(screen.getByText('1. 选择产物类型与构建引擎')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '开始构建并部署到 K8s' })).toBeInTheDocument();

    // Switch to build-only mode.
    fireEvent.click(screen.getByLabelText('仅构建镜像并推送至镜像仓库'));
    expect(screen.getByRole('button', { name: '开始构建并推送镜像' })).toBeInTheDocument();

    // Switch to Kaniko engine.
    fireEvent.click(screen.getByRole('button', { name: 'K8s Kaniko Job（支持 RUN）' }));
    expect(screen.getByText('K8s Kaniko Job 构建配置')).toBeInTheDocument();
    expect(screen.getByRole('button', { name: '保存为默认配置' })).toBeInTheDocument();

    // Switch to Registry & Base Images tab.
    fireEvent.click(screen.getByRole('tab', { name: '仓库与基础镜像' }));
    await waitFor(() => {
      expect(screen.getByText('私有镜像仓库（Harbor / Registry v2）')).toBeInTheDocument();
      expect(screen.getByText('Temurin JDK 17')).toBeInTheDocument();
      expect(screen.getByText('Kaniko 构建默认设置')).toBeInTheDocument();
    });

    // Save Kaniko default settings from Registry tab.
    fireEvent.click(screen.getByRole('button', { name: '保存默认设置' }));
    await waitFor(() => {
      expect(devopsApi.updateDevOpsSettings).toHaveBeenCalledWith({
        defaultKanikoImage: 'harbor.internal/kaniko/executor:v1.23.2',
        defaultHelperImage: '',
        defaultBuildNamespace: 'default',
        defaultBuildServiceAccount: '',
        contextServerURL: '',
      });
    });
  });

  it('warns when Kaniko default image is empty', async () => {
    vi.spyOn(devopsApi, 'getDevOpsConfig').mockResolvedValue({
      registries: [
        {
          id: 'reg-1',
          name: '内网 Harbor',
          url: 'https://harbor.internal',
          type: 'harbor',
        },
      ],
      baseImages: [],
      defaultKanikoImage: '',
      defaultHelperImage: '',
      defaultBuildNamespace: 'default',
      maxUploadMB: 512,
    });

    render(
      <TestContext>
        <ThemeProvider theme={createMuiTheme(lightTheme)}>
          <DevOpsPage />
        </ThemeProvider>
      </TestContext>
    );

    expect(await screen.findByText('DevOps 镜像构建与发版')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'K8s Kaniko Job（支持 RUN）' }));
    expect(screen.getByRole('button', { name: '去配置默认镜像' })).toBeInTheDocument();
  });

  it('handles tasks with null or empty logs without crashing', async () => {
    vi.spyOn(devopsApi, 'listTasks').mockResolvedValue([
      {
        id: 'task-empty',
        status: 'pending',
        step: 'queued',
        engine: 'oci',
        mode: 'build-only',
        artifactType: 'jar',
        artifactName: 'demo.jar',
        baseImage: 'harbor.internal/library/eclipse-temurin:17-jre',
        targetImage: 'harbor.internal/apps/demo:v1',
        logs: null as unknown as string[],
        createdAt: new Date().toISOString(),
        updatedAt: new Date().toISOString(),
      },
    ]);

    render(
      <TestContext>
        <ThemeProvider theme={createMuiTheme(lightTheme)}>
          <DevOpsPage />
        </ThemeProvider>
      </TestContext>
    );

    expect(await screen.findByText('DevOps 镜像构建与发版')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: /任务与日志/ }));
    expect(await screen.findByText('等待执行日志输出...')).toBeInTheDocument();
  });
});
