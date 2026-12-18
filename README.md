<h1>
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="frontend/src/resources/logo-light.svg">
    <img src="frontend/src/resources/logo-dark.svg" alt="Headlamp">
  </picture>
</h1>

[![OpenSSF Best Practices](https://www.bestpractices.dev/projects/7551/badge)](https://www.bestpractices.dev/projects/7551)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/kubernetes-sigs/headlamp/badge)](https://scorecard.dev/viewer/?uri=github.com/kubernetes-sigs/headlamp)
[![FOSSA Status](https://app.fossa.com/api/projects/git%2Bgithub.com%2Fheadlamp-k8s%2Fheadlamp.svg?type=shield)](https://app.fossa.com/projects/git%2Bgithub.com%2Fheadlamp-k8s%2Fheadlamp?ref=badge_shield)

Headlamp is an easy-to-use and extensible Kubernetes web UI.

Headlamp lets you view and manage Kubernetes resources through a graphical interface,
with plugins to extend its functionality.

<div align="center">
  <img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/videos/headlamp_quick_run.gif" alt="Headlamp in action" width="80%">
</div>

## Features

- Vendor-independent Kubernetes UI
- Runs in-cluster or locally as a desktop app
- Multi-cluster support
- Extensible through [plugins](https://github.com/headlamp-k8s/plugins)
- UI controls that reflect user permissions
- Clean, modern UI
- Cancellable create, update, and delete operations
- Logs, terminal access, and a resource editor with documentation
- Read and write access based on user permissions

## Screenshots

<table>
    <tr>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/home.png" alt="Home"></td>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/cluster_chooser.png" alt="Cluster chooser"></td>
    </tr>
    <tr>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/workloads.png" alt="Workloads overview"></td>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/resource_edition.png" alt="Resource editor"></td>
    </tr>
    <tr>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/logs.png" alt="Container logs"></td>
        <td width="33%"><img src="https://raw.githubusercontent.com/kubernetes-sigs/headlamp/screenshots/screenshots/terminal.png" alt="Container terminal"></td>
    </tr>
</table>

## Quick start

To deploy Headlamp in your cluster, follow the
[in-cluster installation guide](https://headlamp.dev/docs/latest/installation/in-cluster/).
Container images are published as `ghcr.io/headlamp-k8s/headlamp` on
[GitHub Container Registry](https://github.com/orgs/headlamp-k8s/packages).

To run Headlamp locally, install the
[desktop application](https://headlamp.dev/docs/latest/installation/desktop/)
for [Linux](https://headlamp.dev/docs/latest/installation/desktop/linux-installation),
[macOS](https://headlamp.dev/docs/latest/installation/desktop/mac-installation),
or [Windows](https://headlamp.dev/docs/latest/installation/desktop/win-installation).
Make sure your kubeconfig is configured for the clusters you want to access.
See the [desktop configuration options](https://headlamp.dev/docs/latest/installation/desktop/#use-a-non-default-kube-config-file)
to use a non-default kubeconfig file or multiple files.

### 内网增强版：快速构建与 Kubernetes 部署指南

本仓库在官方 Headlamp 主线基础上，针对**内网无公网环境**增强了以下能力（**零外部数据库依赖**，无需部署 MySQL/Redis）：

- **Web 端动态导入外部集群**：开启 `-enable-dynamic-clusters` 后，首页与侧边栏直接提供原生 **Add Cluster → Load from KubeConfig** 入口；同时支持通过 Secret 挂载外部 kubeconfig（`-kubeconfig`）热加载。
- **DevOps 镜像构建与发版**（入口位于首页侧边栏，以及集群视图侧边栏 **Workloads** 与 **存储** 之间）：
  - 支持上传 Java `.jar`、前端压缩包（`.zip` / `.tar.gz` / `.tgz`，自动识别 `dist/` 并可选注入 SPA `nginx.conf`）或自定义 `Dockerfile`。
  - **双构建引擎**：支持 **纯 Go OCI 引擎**（免 Docker Daemon、免特权容器、秒级直推私有仓库）与 **K8s Kaniko Job 引擎**（支持任意 `RUN` 指令，大包自动走 K8s API 流式上传或 `-devops-context-url` 拉取；无公网默认镜像，支持在页面「仓库与基础镜像 → Kaniko 构建默认设置」保存默认内网镜像，或通过 `-devops-kaniko-image` / `-devops-helper-image` 固定默认值）。
  - **私有仓库与基础镜像管理**：支持页面管理 Harbor / Docker Registry v2（HTTP、跳过自签 TLS、自定义 CA）、在线选择已有 Project / 镜像 / Tag，也支持通过 `-devops-config` 预置只读默认配置。
  - **两种执行模式**：支持「仅构建推送镜像」或「推送后直接新建/滚动更新 K8s Deployment 与可选 Service（ClusterIP / NodePort）」，并自动创建/更新 `ImagePullSecret`。

> **Kubernetes 版本兼容说明**：基础管理支持 **Kubernetes 1.21 ~ 1.37**（`client-go v0.37.1`）；在 `-in-cluster` 模式下使用页面动态导入外部集群或端口转发时，**宿主集群建议使用 Kubernetes 1.28+**，被导入的外部集群为 1.21+ 即可。

#### 快速部署到 Kubernetes（4 步完成）

##### 第 1 步：拉取代码并进入目录

```bash
git clone https://gitee.com/pipidongking/headlamp.git
cd headlamp
```

##### 第 2 步：构建并推送镜像到私有仓库

直接使用仓库内置的 [deploy/in-cluster-external-clusters/Dockerfile.legacy](./deploy/in-cluster-external-clusters/Dockerfile.legacy)（兼容旧版 `docker build`，无需 `buildx`，已内置国内镜像源与 Go/npm 代理）：

```bash
docker login <registry>
docker build --network=host \
  --build-arg http_proxy=$http_proxy \
  --build-arg https_proxy=$https_proxy \
  -t <registry>/<project>/headlamp:v1.0.0 \
  -f deploy/in-cluster-external-clusters/Dockerfile.legacy .
docker push <registry>/<project>/headlamp:v1.0.0
```

> 若构建机完全无外网，可在有依赖缓存的开发机上执行 `PUBLIC_URL=/ npm run frontend:build` 与 `cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o ./headlamp-server-linux ./cmd/`，将产物拷到目标机配合内网 `alpine` 镜像打包即可。

##### 第 3 步：修改 YAML 配置并执行 `kubectl apply`

1. 若目标镜像仓库项目为私有，先创建拉取密钥：

```bash
kubectl -n kube-system create secret docker-registry harbor-regcred \
  --docker-server=<registry> \
  --docker-username=<username> \
  --docker-password='<password>'
```

2. 打开 [deploy/in-cluster-external-clusters/headlamp-external-clusters.yaml](./deploy/in-cluster-external-clusters/headlamp-external-clusters.yaml)，按需修改以下几处：
   - **`image`**：改为第 2 步推送的镜像地址 `<registry>/<project>/headlamp:v1.0.0`
   - **`imagePullSecrets`**：若仓库需要认证，取消 `harbor-regcred` 注释
   - **`Service`**：默认 `NodePort`（`30080`），可按需改端口或改 `ClusterIP` 配合 Ingress
   - **`args`**：已内置 `-in-cluster`、`-session-ttl=86400`（24 小时会话）、`-enable-dynamic-clusters`、内网网段/端口白名单、`-devops-data-dir=/headlamp/devops-data` 与 `-devops-context-url`；如不挂 PVC 又希望固化内网 Kaniko 镜像，可取消 `-devops-kaniko-image` 注释并填入私有仓库地址

3. **（推荐）配置 PVC 持久化 DevOps 配置与构建发版记录**（不挂 PVC 也能运行，但 Pod 重建后页面上手动配的 Harbor 与历史构建记录会丢失）：

   - **① 查看集群是否已有 StorageClass**：
     ```bash
     kubectl get storageclass
     ```
   - **② 创建 PVC（按集群情况二选一）**：
     - **情况 A：集群已有 StorageClass（如 NFS / Ceph / Longhorn / 云盘，推荐）**
       ```bash
       kubectl apply -f - <<EOF
       apiVersion: v1
       kind: PersistentVolumeClaim
       metadata:
         name: headlamp-devops-data
         namespace: kube-system
       spec:
         accessModes:
           - ReadWriteOnce
         # 若集群没有标记 (default) 的默认 StorageClass，取消下一行注释并改为 kubectl get sc 看到的名称
         # storageClassName: nfs-client
         resources:
           requests:
             storage: 1Gi
       EOF
       ```
     - **情况 B：集群没有 StorageClass（内网测试/单机集群，用 `hostPath` 静态 PV + PVC）**
       先在调度节点创建目录并授权给 Headlamp 容器运行用户（UID `100` / GID `101`）：
       ```bash
       mkdir -p /data/headlamp-devops && chown -R 100:101 /data/headlamp-devops
       ```
       再创建静态 PV 与 PVC（`persistentVolumeReclaimPolicy: Retain` 可避免误删 PVC 时丢失数据）：
       ```bash
       kubectl apply -f - <<EOF
       apiVersion: v1
       kind: PersistentVolume
       metadata:
         name: headlamp-devops-pv
       spec:
         capacity:
           storage: 1Gi
         accessModes:
           - ReadWriteOnce
         persistentVolumeReclaimPolicy: Retain
         storageClassName: manual
         hostPath:
           path: /data/headlamp-devops
           type: DirectoryOrCreate
       ---
       apiVersion: v1
       kind: PersistentVolumeClaim
       metadata:
         name: headlamp-devops-data
         namespace: kube-system
       spec:
         storageClassName: manual
         accessModes:
           - ReadWriteOnce
         resources:
           requests:
             storage: 1Gi
       EOF
       ```
       > 注意：多节点集群使用 `hostPath` 时，建议在 Deployment 中通过 `nodeSelector` 或 `nodeName` 将 Headlamp 固定到建了该目录的节点。
   - **③ 确认 PVC 已创建**：
     ```bash
     kubectl -n kube-system get pvc headlamp-devops-data
     ```
     正常应显示 `Bound`（若 StorageClass 为 `WaitForFirstConsumer`，会在下方 Deployment 启动后自动变为 `Bound`）。
   - **④ 在 [headlamp-external-clusters.yaml](./deploy/in-cluster-external-clusters/headlamp-external-clusters.yaml) 中打开 `devops-data` 挂载**（取消对应注释，仅保留 `devops-data` 项即可）：
     ```yaml
     # 在 containers[0] 下：
     volumeMounts:
       - name: devops-data
         mountPath: /headlamp/devops-data

     # 在 spec.template.spec 下（与 containers 同级）：
     volumes:
       - name: devops-data
         persistentVolumeClaim:
           claimName: headlamp-devops-data
     ```
     （如需同时通过 Secret 预置只读 Harbor 配置，可参考 [devops-preset.example.json](./deploy/in-cluster-external-clusters/devops-preset.example.json) 创建 `headlamp-devops-preset` Secret 并一并取消 `devops-preset` 注释。）

4. 应用部署清单并确认 Pod 就绪：

```bash
kubectl apply -f deploy/in-cluster-external-clusters/headlamp-external-clusters.yaml
kubectl -n kube-system get pods,svc,pvc -l app.kubernetes.io/name=headlamp
```

   （可选）验证 PVC 持久化是否生效：在页面配好 Harbor 后执行：
   ```bash
   kubectl -n kube-system exec deploy/headlamp -- ls -la /headlamp/devops-data
   kubectl -n kube-system rollout restart deployment/headlamp
   ```
   重启后刷新 DevOps 页面，已配置的 Harbor、基础镜像以及构建与发版记录（含日志）应依然保留。

> 如需使用 Helm Chart（`./charts/headlamp`）部署或通过 Secret 挂载外部集群 kubeconfig，详见 [deploy/in-cluster-external-clusters/README.md](./deploy/in-cluster-external-clusters/README.md)。

##### 第 4 步：创建永久登录 Token 并访问

1. 创建宿主集群管理员 ServiceAccount 与**永久有效**的 Token Secret（按需将 `cluster-admin` 替换为更小权限的角色；浏览器登录会话有效期由 `-session-ttl=86400` 控制为 24 小时）：

```bash
kubectl -n kube-system create serviceaccount headlamp-admin
kubectl create clusterrolebinding headlamp-admin \
  --serviceaccount=kube-system:headlamp-admin \
  --clusterrole=cluster-admin

kubectl apply -f - <<EOF
apiVersion: v1
kind: Secret
metadata:
  name: headlamp-admin-token
  namespace: kube-system
  annotations:
    kubernetes.io/service-account.name: "headlamp-admin"
type: kubernetes.io/service-account-token
EOF

kubectl -n kube-system get secret headlamp-admin-token -o jsonpath='{.data.token}' | base64 -d && echo
```

2. 浏览器访问 `http://<任意K8s节点IP>:30080`，粘贴输出的永久 Token 登录即可。

#### 本地开发运行

```bash
npm run backend:build
npm start
```

前端访问 `http://localhost:3000/`，后端默认监听 `http://127.0.0.1:4466`（开发模式已自动开启 `-enable-dynamic-clusters`）。

#### 权限与数据存储说明

- **RBAC 权限**：Headlamp Pod 自身无需绑定 `cluster-admin`；所有集群操作、DevOps Kaniko 构建与 Deployment/Service 发版均使用当前登录用户的 K8s Token / kubeconfig 权限执行。
- **数据存储**：平台不依赖外部数据库。页面配置的仓库、基础镜像与 Kaniko 默认设置保存在 `-devops-data-dir/devops-state.json`，构建与发版记录及日志保存在 `-devops-data-dir/devops-tasks.json`（保留最近 100 条；重启时未完成的任务自动标记为中断）。挂载 PVC 到 `-devops-data-dir` 后，Pod 重启或升级均不丢失配置与历史记录；误删 PVC 不会影响已推送的 Harbor 镜像与已部署的 K8s 工作负载。

### Access and permissions

Headlamp uses Kubernetes [role-based access control (RBAC)](https://kubernetes.io/docs/reference/access-authn-authz/rbac)
to determine which resources you can view and which actions you can perform.
The resources available in Headlamp depend on the permissions granted to your credentials.

For token-based authentication, see how to
[create a service account token](https://headlamp.dev/docs/latest/installation/#create-a-service-account-token).

## Quick start for contributors

Want to hack on Headlamp? We'd love your help!

See the [contributing guidelines](./CONTRIBUTING.md) for local development setup,
build instructions, and platform-specific tips.

For more detailed documentation, see the [development guide](https://headlamp.dev/docs/latest/development/).

## Tested platforms

See the [Kubernetes platforms](./docs/platforms.md) Headlamp has been tested with.
Please contribute results for other platforms or report regressions.

## Extensions and plugins

Browse [Headlamp plugins on Artifact Hub](https://artifacthub.io/packages/search?kind=21&sort=relevance&page=1)
for published plugins.

See the [plugins repository](https://github.com/headlamp-k8s/plugins) for official plugins.

### Plugin development

To extend Headlamp for your use cases, see the
[plugin development guide](https://headlamp.dev/docs/latest/development/plugins/).

## Get involved

Join the community and contribute:

- [Contribution guidelines](https://headlamp.dev/docs/latest/contributing/)
- [Code of Conduct](./code-of-conduct.md)
- [#headlamp channel on Kubernetes Slack](https://kubernetes.slack.com/messages/headlamp)
- [Monthly community meeting](https://zoom-lfx.platform.linuxfoundation.org/meetings/headlamp)

## Roadmap and release planning

Track upcoming releases in [GitHub milestones](https://github.com/kubernetes-sigs/headlamp/milestones)
and proposed changes in [GitHub issues](https://github.com/kubernetes-sigs/headlamp/issues).
See the [release notes](https://github.com/kubernetes-sigs/headlamp/releases) for changes in published versions.

## License

Headlamp is released under the terms of the [Apache 2.0](./LICENSE) license.

## Frequently asked questions

For more information about Headlamp, see the [Headlamp FAQ](https://headlamp.dev/docs/latest/faq/).
