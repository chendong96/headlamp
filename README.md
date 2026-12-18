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

### 内网增强版：外部集群导入与 DevOps 镜像构建/发版部署指南

本仓库在官方 Headlamp 主线基础上，针对**内网无公网环境**补充了两项开箱即用的能力：

- **Web 端动态导入外部集群**：开启 `-enable-dynamic-clusters` 后，浏览器模式首页与侧边栏直接提供原生 **Add Cluster → Load from KubeConfig** 入口；同时支持通过 Secret 挂载外部 kubeconfig（`-kubeconfig`）热加载。
- **DevOps 镜像构建与发版**（入口位于首页侧边栏，以及集群视图侧边栏 **Workloads** 与 **存储** 之间）：
  - 支持上传 Java `.jar`、前端构建压缩包（`.zip` / `.tar.gz` / `.tgz`，自动识别 `dist/` 并可选注入 SPA `nginx.conf`）或自定义 `Dockerfile`。
  - **双构建引擎**：
    - **纯 Go OCI 引擎（推荐）**：直接从内网私有仓库读取基础镜像元数据并追加应用层推送，免 Docker Daemon、免特权容器、秒级完成。
    - **K8s Kaniko Job 引擎**：在集群内拉起内网 Kaniko Executor Job 执行完整 Dockerfile（支持任意 `RUN` 指令）；构建上下文超过 700 KiB 时自动通过 K8s API `pods/exec` 流式上传（集群内部署也可配置 `-devops-context-url` 加速）。
  - **私有仓库与基础镜像管理**：支持通过 `-devops-config` 预置只读配置，也支持在页面动态管理 Harbor / Docker Registry v2（支持 HTTP、跳过自签 TLS 校验、自定义 CA PEM）、在线浏览镜像与 Tag、推送目标下拉选择已有 Project。
  - **两类执行模式**：支持「仅构建并推送镜像仓库」或「推送后直接部署/滚动更新 K8s Deployment 与可选 Service（ClusterIP / NodePort）」，并可自动创建/更新 `ImagePullSecret`。

> **Kubernetes 版本兼容说明**：基础集群管理兼容 **Kubernetes 1.21 ~ 1.37**（后端基于 `client-go v0.37.1`）；在 `-in-cluster` 模式下使用页面动态导入外部集群或端口转发时，**宿主集群建议使用 Kubernetes 1.28+**（依赖稳定版 `SelfSubjectReview` API），被导入的外部集群为 1.21+ 即可。

#### 1. 本地开发运行

在仓库根目录执行：

```bash
npm run backend:build
npm start
```

启动后访问前端 `http://localhost:3000/`（后端默认监听 `http://127.0.0.1:4466`，开发模式已自动启用 `-enable-dynamic-clusters`）。

#### 2. 构建自定义镜像并推送到内网镜像仓库

部署到 K8s 时需使用基于当前源码构建的镜像（官方 `ghcr.io/headlamp-k8s/headlamp` 镜像不含上述 Web 入口与 DevOps 模块）。

**方式 A：本机交叉编译 + 内网基础镜像精简打包（推荐，零外网依赖）**

在仓库根目录执行（按目标 K8s 节点 CPU 架构选择 `amd64` 或 `arm64`）：

```bash
PUBLIC_URL=/ npm run frontend:build
cd backend && CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -o ./headlamp-server-linux ./cmd/ && cd ..
```

准备精简 `Dockerfile.intranet`（将 `<registry>` 替换为你的内网 Harbor 地址）：

```dockerfile
FROM <registry>/alpine:latest
RUN addgroup -S headlamp && adduser -S headlamp -G headlamp
WORKDIR /headlamp
COPY backend/headlamp-server-linux /headlamp/headlamp-server
COPY frontend/build /headlamp/frontend
RUN mkdir -p /headlamp/plugins /headlamp/devops-data && chown -R headlamp:headlamp /headlamp
USER headlamp
EXPOSE 4466
ENTRYPOINT ["/headlamp/headlamp-server", "-html-static-dir", "/headlamp/frontend", "-plugins-dir", "/headlamp/plugins"]
```

构建并推送至私有镜像仓库：

```bash
docker build --platform linux/amd64 -f Dockerfile.intranet -t <registry>/<project>/headlamp:v1.0.0 .
docker push <registry>/<project>/headlamp:v1.0.0
```

**方式 B：可访问外网时直接使用官方 [Dockerfile](./Dockerfile)**

```bash
docker buildx build --platform linux/amd64 \
  -t <registry>/<project>/headlamp:v1.0.0 \
  -f Dockerfile --push .
```

#### 3. 准备 Kubernetes Secret（按需）

1. 若目标镜像仓库项目为私有，创建拉取密钥：

```bash
kubectl -n kube-system create secret docker-registry harbor-regcred \
  --docker-server=<registry> \
  --docker-username=<username> \
  --docker-password='<password>'
```

2. （可选）预置默认镜像仓库、基础镜像与内网 Kaniko 镜像，参考 [deploy/in-cluster-external-clusters/devops-preset.example.json](./deploy/in-cluster-external-clusters/devops-preset.example.json) 修改后创建 Secret：

```bash
kubectl -n kube-system create secret generic headlamp-devops-preset \
  --from-file=preset.json=deploy/in-cluster-external-clusters/devops-preset.example.json
```

#### 4. 使用 Helm 部署到 Kubernetes 集群

基于仓库内置官方 Chart [`./charts/headlamp`](./charts/headlamp) 编写 `my-values.yaml`（更多部署模板与纯 YAML 清单见 [deploy/in-cluster-external-clusters/README.md](./deploy/in-cluster-external-clusters/README.md)）：

```yaml
replicaCount: 1

image:
  registry: <registry>
  repository: <project>/headlamp
  tag: "v1.0.0"
  pullPolicy: IfNotPresent

imagePullSecrets:
  - name: harbor-regcred

config:
  inCluster: true
  inClusterContextName: "main"
  # 浏览器登录会话有效期：24 小时（86400 秒）
  sessionTTL: 86400
  extraArgs:
    # 开启页面动态导入外部集群
    - "-enable-dynamic-clusters"
    # DevOps 仓库与基础镜像配置持久化目录
    - "-devops-data-dir=/headlamp/devops-data"
    # 集群内 Kaniko 大包拉取地址（可选；不填会自动通过 K8s API 流式上传）
    - "-devops-context-url=http://headlamp.kube-system.svc.cluster.local"
    # 可选：挂载预置 DevOps 配置文件
    # - "-devops-config=/headlamp/devops-config/preset.json"
  # 放行内网外部集群网段与自定义端口（生产建议收敛为实际 API Server CIDR）
  dynamicClusterAllowedNetworks: "10.0.0.0/8,172.16.0.0/12,192.168.0.0/16"
  dynamicClusterAllowedPorts: "8443,30000-32767"

podSecurityContext:
  fsGroup: 101

persistentVolumeClaim:
  enabled: true
  accessModes:
    - ReadWriteOnce
  size: 1Gi
  # storageClassName: "<StorageClass名称>"

volumeMounts:
  - name: devops-data
    mountPath: /headlamp/devops-data
  # - name: devops-preset
  #   mountPath: /headlamp/devops-config
  #   readOnly: true

volumes:
  - name: devops-data
    persistentVolumeClaim:
      claimName: headlamp
  # - name: devops-preset
  #   secret:
  #     secretName: headlamp-devops-preset
  #     defaultMode: 0440

service:
  type: NodePort # 或使用 ClusterIP + Ingress 暴露
  port: 80
```

在仓库根目录执行安装或升级：

```bash
helm upgrade --install headlamp ./charts/headlamp \
  --namespace kube-system \
  -f my-values.yaml
```

#### 5. 登录验证、RBAC 与数据说明

- **创建宿主集群登录 Token**（按需将 `cluster-admin` 替换为更小权限的角色）：

  1. 创建 ServiceAccount 与角色绑定：

```bash
kubectl -n kube-system create serviceaccount headlamp-admin
kubectl create clusterrolebinding headlamp-admin \
  --serviceaccount=kube-system:headlamp-admin \
  --clusterrole=cluster-admin
```

  2. 获取永久有效的 Token（创建 `kubernetes.io/service-account-token` Secret，除非手动删除否则永不过期；浏览器会话有效期为 24 小时）：

```bash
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

- **权限模型**：Headlamp Pod 本身无需绑定 `cluster-admin`；DevOps 的 Kaniko 构建和 Deployment/Service 发版均使用当前登录用户对目标集群的 K8s RBAC 凭证执行。
- **数据存储**：页面维护的私有仓库与基础镜像预设保存在 `-devops-data-dir/devops-state.json`（挂载 PVC 后 Pod 重启不丢失）；构建与发版任务记录及实时日志目前保存在进程内存中（最多保留最近 100 条），Pod/进程重启后会清空。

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
