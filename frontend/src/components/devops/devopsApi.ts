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

import { getAppUrl } from '../../helpers/getAppUrl';
import { getHeadlampAPIHeaders } from '../../helpers/getHeadlampAPIHeaders';
import { findKubeconfigByClusterName } from '../../stateless/findKubeconfigByClusterName';

export type BuildEngine = 'oci' | 'kaniko';
export type ArtifactType = 'jar' | 'frontend' | 'custom';
export type ExecutionMode = 'build-only' | 'build-and-deploy';
export type RegistryType = 'harbor' | 'registry';
export type TaskStatus = 'pending' | 'running' | 'succeeded' | 'failed';

export interface RegistryConfig {
  id: string;
  name: string;
  url: string;
  type: RegistryType;
  username?: string;
  password?: string;
  hasPassword?: boolean;
  plainHTTP?: boolean;
  insecureSkipTLS?: boolean;
  caCertPEM?: string;
  readOnly?: boolean;
}

export interface BaseImagePreset {
  id: string;
  name: string;
  image: string;
  artifactType: 'jar' | 'frontend' | 'any';
  registryId?: string;
  description?: string;
  defaultPort?: number;
  workDir?: string;
  readOnly?: boolean;
}

export interface DevOpsConfigView {
  registries: RegistryConfig[];
  baseImages: BaseImagePreset[];
  defaultKanikoImage: string;
  defaultHelperImage: string;
  defaultBuildNamespace: string;
  defaultBuildServiceAccount?: string;
  contextServerURL?: string;
  maxUploadMB: number;
}

export interface DevOpsSettingsPayload {
  defaultKanikoImage: string;
  defaultHelperImage: string;
  defaultBuildNamespace: string;
  defaultBuildServiceAccount: string;
  contextServerURL: string;
}

export interface EnvVarItem {
  name: string;
  value: string;
}

export interface BuildOptions {
  javaOpts?: string;
  extraArgs?: string;
  workDir?: string;
  appPort?: number;
  nginxRoot?: string;
  spaFallback: boolean;
  customNginxConf?: string;
  env?: EnvVarItem[];
  targetArch?: string;
  kanikoImage?: string;
  helperImage?: string;
  buildCluster?: string;
  buildNamespace?: string;
  buildServiceAccount?: string;
  customDockerfile?: string;
  contextServerURL?: string;
}

export interface DeployOptions {
  cluster: string;
  namespace: string;
  appName: string;
  replicas: number;
  containerPort: number;
  imagePullPolicy?: string;
  imagePullSecretName?: string;
  createPullSecret: boolean;
  env?: EnvVarItem[];
  cpuRequest?: string;
  cpuLimit?: string;
  memoryRequest?: string;
  memoryLimit?: string;
  createService: boolean;
  serviceType?: 'ClusterIP' | 'NodePort';
  servicePort?: number;
  nodePort?: number;
}

export interface TaskRequestPayload {
  engine: BuildEngine;
  mode: ExecutionMode;
  artifactType: ArtifactType;
  sourceRegistryId?: string;
  targetRegistryId: string;
  baseImage: string;
  targetRepository: string;
  targetTag: string;
  build: BuildOptions;
  deploy: DeployOptions;
}

export interface TaskRecord {
  id: string;
  status: TaskStatus;
  step: string;
  engine: BuildEngine;
  mode: ExecutionMode;
  artifactType: ArtifactType;
  artifactName: string;
  baseImage: string;
  targetImage: string;
  imageDigest?: string;
  cluster?: string;
  namespace?: string;
  appName?: string;
  kanikoJobName?: string;
  deploymentName?: string;
  serviceName?: string;
  error?: string;
  logs: string[];
  createdAt: string;
  updatedAt: string;
  finishedAt?: string;
}

export interface DeploymentSummary {
  name: string;
  image: string;
  replicas: number;
  containerPort: number;
}

function apiUrl(path: string): string {
  const base = getAppUrl().replace(/\/+$/, '');
  const clean = path.startsWith('/') ? path : `/${path}`;
  return `${base}${clean}`;
}

async function buildClusterHeaders(clusterName?: string): Promise<Record<string, string>> {
  const headers: Record<string, string> = {
    ...getHeadlampAPIHeaders(),
  };

  if (clusterName) {
    try {
      const kubeconfig = await findKubeconfigByClusterName(clusterName);
      if (kubeconfig) {
        headers.KUBECONFIG = kubeconfig;
      }
    } catch {
      // Ignore IndexedDB lookup errors for non-stateless clusters.
    }
  }

  return headers;
}

async function parseResponse<T>(res: Response): Promise<T> {
  const text = await res.text();
  let data: any = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!res.ok) {
    throw new Error(data?.error || `HTTP ${res.status} ${res.statusText}`);
  }
  return data as T;
}

export async function getDevOpsConfig(): Promise<DevOpsConfigView> {
  const res = await fetch(apiUrl('/devops/config'), {
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  return parseResponse<DevOpsConfigView>(res);
}

export async function updateDevOpsSettings(
  settings: DevOpsSettingsPayload
): Promise<DevOpsConfigView> {
  const res = await fetch(apiUrl('/devops/settings'), {
    method: 'PUT',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...getHeadlampAPIHeaders(),
    },
    body: JSON.stringify(settings),
  });
  return parseResponse<DevOpsConfigView>(res);
}

export async function upsertRegistry(reg: Partial<RegistryConfig>): Promise<RegistryConfig> {
  const isEdit = !!reg.id;
  const endpoint = isEdit
    ? `/devops/registries/${encodeURIComponent(reg.id!)}`
    : '/devops/registries';
  const res = await fetch(apiUrl(endpoint), {
    method: isEdit ? 'PUT' : 'POST',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...getHeadlampAPIHeaders(),
    },
    body: JSON.stringify(reg),
  });
  return parseResponse<RegistryConfig>(res);
}

export async function deleteRegistry(id: string): Promise<void> {
  const res = await fetch(apiUrl(`/devops/registries/${encodeURIComponent(id)}`), {
    method: 'DELETE',
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  await parseResponse(res);
}

export async function testRegistry(id: string): Promise<{ ok: boolean; message: string }> {
  const res = await fetch(apiUrl(`/devops/registries/${encodeURIComponent(id)}/test`), {
    method: 'POST',
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  return parseResponse<{ ok: boolean; message: string }>(res);
}

export async function listProjects(
  registryId: string
): Promise<{ projects: string[]; source: string }> {
  const res = await fetch(apiUrl(`/devops/registries/${encodeURIComponent(registryId)}/projects`), {
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  return parseResponse<{ projects: string[]; source: string }>(res);
}

export async function listRepositories(
  registryId: string,
  query = ''
): Promise<{ repositories: string[]; source: string }> {
  const q = query ? `?q=${encodeURIComponent(query)}` : '';
  const res = await fetch(
    apiUrl(`/devops/registries/${encodeURIComponent(registryId)}/repositories${q}`),
    {
      credentials: 'include',
      headers: getHeadlampAPIHeaders(),
    }
  );
  return parseResponse<{ repositories: string[]; source: string }>(res);
}

export async function listTags(
  registryId: string,
  repo: string
): Promise<{ repository: string; tags: string[] }> {
  const res = await fetch(
    apiUrl(
      `/devops/registries/${encodeURIComponent(registryId)}/tags?repo=${encodeURIComponent(repo)}`
    ),
    {
      credentials: 'include',
      headers: getHeadlampAPIHeaders(),
    }
  );
  return parseResponse<{ repository: string; tags: string[] }>(res);
}

export async function addBaseImage(img: Partial<BaseImagePreset>): Promise<BaseImagePreset> {
  const res = await fetch(apiUrl('/devops/base-images'), {
    method: 'POST',
    credentials: 'include',
    headers: {
      'Content-Type': 'application/json',
      ...getHeadlampAPIHeaders(),
    },
    body: JSON.stringify(img),
  });
  return parseResponse<BaseImagePreset>(res);
}

export async function deleteBaseImage(id: string): Promise<void> {
  const res = await fetch(apiUrl(`/devops/base-images/${encodeURIComponent(id)}`), {
    method: 'DELETE',
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  await parseResponse(res);
}

export async function listTasks(): Promise<TaskRecord[]> {
  const res = await fetch(apiUrl('/devops/tasks'), {
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  const data = await parseResponse<{ tasks: TaskRecord[] }>(res);
  return data.tasks || [];
}

export async function getTask(id: string): Promise<TaskRecord> {
  const res = await fetch(apiUrl(`/devops/tasks/${encodeURIComponent(id)}`), {
    credentials: 'include',
    headers: getHeadlampAPIHeaders(),
  });
  return parseResponse<TaskRecord>(res);
}

export async function createTask(
  payload: TaskRequestPayload,
  file: File | null
): Promise<TaskRecord> {
  const formData = new FormData();
  formData.append('payload', JSON.stringify(payload));
  if (file) {
    formData.append('file', file, file.name);
  }

  const clusterForHeaders =
    payload.mode === 'build-and-deploy'
      ? payload.deploy.cluster
      : payload.engine === 'kaniko'
      ? payload.build.buildCluster
      : undefined;

  const endpoint = clusterForHeaders
    ? `/clusters/${encodeURIComponent(clusterForHeaders)}/devops/tasks`
    : '/devops/tasks';

  const headers = await buildClusterHeaders(clusterForHeaders);
  const res = await fetch(apiUrl(endpoint), {
    method: 'POST',
    credentials: 'include',
    headers,
    body: formData,
  });
  return parseResponse<TaskRecord>(res);
}

export async function listClusterNamespaces(clusterName: string): Promise<string[]> {
  const headers = await buildClusterHeaders(clusterName);
  const res = await fetch(
    apiUrl(`/clusters/${encodeURIComponent(clusterName)}/devops/namespaces`),
    {
      credentials: 'include',
      headers,
    }
  );
  const data = await parseResponse<{ namespaces: string[] }>(res);
  return data.namespaces || [];
}

export async function listNamespaceDeployments(
  clusterName: string,
  namespace: string
): Promise<DeploymentSummary[]> {
  const headers = await buildClusterHeaders(clusterName);
  const res = await fetch(
    apiUrl(
      `/clusters/${encodeURIComponent(clusterName)}/devops/namespaces/${encodeURIComponent(
        namespace
      )}/deployments`
    ),
    {
      credentials: 'include',
      headers,
    }
  );
  const data = await parseResponse<{ deployments: DeploymentSummary[] }>(res);
  return data.deployments || [];
}

export function extractRegistryHost(url: string): string {
  const trimmed = url.trim().replace(/\/+$/, '');
  return trimmed.replace(/^https?:\/\//i, '');
}

export function previewDockerfile(
  payload: Pick<TaskRequestPayload, 'artifactType' | 'baseImage' | 'build'>,
  artifactFileName: string
): string {
  if (payload.build.customDockerfile && payload.build.customDockerfile.trim() !== '') {
    return payload.build.customDockerfile;
  }

  const lines: string[] = [`FROM ${payload.baseImage || '<请选择基础镜像>'}`];
  for (const env of payload.build.env || []) {
    if (env.name.trim()) {
      lines.push(`ENV ${env.name.trim()}=${JSON.stringify(env.value)}`);
    }
  }

  if (payload.artifactType === 'jar') {
    const workDir = (payload.build.workDir || '/app').trim() || '/app';
    const port = payload.build.appPort || 8080;
    const file = artifactFileName || 'app.jar';
    const jarTarget = `${workDir.replace(/\/+$/, '')}/app.jar`;
    const parts = [
      'java',
      ...(payload.build.javaOpts || '').trim().split(/\s+/).filter(Boolean),
      '-jar',
      jarTarget,
      ...(payload.build.extraArgs || '').trim().split(/\s+/).filter(Boolean),
    ];
    lines.push(`WORKDIR ${workDir}`);
    lines.push(`COPY ${file} ${jarTarget}`);
    lines.push(`EXPOSE ${port}`);
    lines.push(`ENTRYPOINT [${parts.map(p => JSON.stringify(p)).join(', ')}]`);
  } else if (payload.artifactType === 'frontend') {
    const root = (payload.build.nginxRoot || '/usr/share/nginx/html').trim().replace(/\/+$/, '');
    const port = payload.build.appPort || 80;
    lines.push(`COPY dist/ ${root}/`);
    if (payload.build.spaFallback || (payload.build.customNginxConf || '').trim()) {
      lines.push('COPY default.conf /etc/nginx/conf.d/default.conf');
    }
    lines.push(`EXPOSE ${port}`);
  }

  return lines.join('\n') + '\n';
}
