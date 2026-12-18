# Headlamp 集群内部署与外部 K8s 集群导入指南

本目录提供基于官方 Headlamp 原生能力的 **K8s 集群内部署（Helm / YAML）** 配置，在不魔改源码的前提下同时支持：

1. **保留宿主 K8s 集群管理**（`-in-cluster`，上下文名 `main`）
2. **页面动态导入外部集群**（`-enable-dynamic-clusters`，浏览器侧无状态保存、按用户隔离）
3. **运维统一挂载外部集群 kubeconfig**（`-kubeconfig` + K8s `Secret`，支持热更新）

> 所有命令默认在仓库根目录执行。

## 一、部署方式

### 方式 A：Helm 部署 + 页面动态导入外部集群（推荐）

直接使用仓库内的官方 Helm Chart [`charts/headlamp`](../../charts/headlamp) 和 [`values-dynamic-clusters.yaml`](./values-dynamic-clusters.yaml)：

```bash
helm upgrade --install headlamp ./charts/headlamp \
  --namespace kube-system \
  -f deploy/in-cluster-external-clusters/values-dynamic-clusters.yaml
```

如需收敛允许导入的外部集群网段或端口，修改 `values-dynamic-clusters.yaml` 中的：

- `config.dynamicClusterAllowedNetworks`（默认仅允许公网 IP；内网集群需放行对应 CIDR，云元数据网段始终禁止）
- `config.dynamicClusterAllowedPorts`（默认允许 `443` 和 `6443`）

### 方式 B：Helm 部署 + Secret 统一挂载外部集群 kubeconfig

如果希望运维统一预置多个外部集群供团队查看，并支持更新 Secret 自动热加载：

1. 将一个或多个外部集群的 kubeconfig 合并并内联证书后创建 Secret：

```bash
KUBECONFIG=/path/to/ext1.yaml:/path/to/ext2.yaml \
  kubectl config view --flatten > /tmp/external-clusters.kubeconfig

kubectl -n kube-system create secret generic headlamp-external-kubeconfigs \
  --from-file=config=/tmp/external-clusters.kubeconfig \
  --dry-run=client -o yaml | kubectl apply -f -

rm -f /tmp/external-clusters.kubeconfig
```

2. 使用 [`values-mounted-kubeconfig.yaml`](./values-mounted-kubeconfig.yaml) 部署：

```bash
helm upgrade --install headlamp ./charts/headlamp \
  --namespace kube-system \
  -f deploy/in-cluster-external-clusters/values-mounted-kubeconfig.yaml
```

后续更新 `headlamp-external-kubeconfigs` Secret 时，Headlamp 会自动检测变更并重载集群列表，无需重启 Pod。

### 方式 C：纯 Kubernetes YAML 部署

如果不使用 Helm，直接应用 [`headlamp-external-clusters.yaml`](./headlamp-external-clusters.yaml)：

```bash
kubectl apply -f deploy/in-cluster-external-clusters/headlamp-external-clusters.yaml
```

## 二、访问与登录宿主集群

临时本地访问可通过端口转发（生产环境建议配置 Ingress + HTTPS）：

```bash
kubectl -n kube-system port-forward svc/headlamp 8080:80
```

打开浏览器访问 `http://localhost:8080`。

> **重要**：在 `-in-cluster` 模式下使用页面动态导入外部集群时，需先使用有效的宿主集群凭证（ServiceAccount Token 或 OIDC）登录宿主集群 `main`，Headlamp 会向宿主集群发起 `SelfSubjectReview` 校验身份后，才允许该用户建立外部集群会话。

如需创建用于登录宿主集群的**永久有效** ServiceAccount Token（浏览器会话有效期为 24 小时；请按需将 `cluster-admin` 替换为更小权限的 Role/ClusterRole）：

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

将输出的永久 Token 粘贴到 Headlamp 登录页即可进入宿主集群。

## 三、在页面导入外部 K8s 集群

1. 为目标外部集群准备一份**内联证书与凭证**的 kubeconfig（不可包含本机文件路径或 `exec` 认证插件）：

```bash
kubectl --kubeconfig=/path/to/external.kubeconfig config view --flatten --minify > external-inline.yaml
```

2. 在 Headlamp 页面点击 **Add Cluster**（添加集群）→ **Load from KubeConfig**，上传或粘贴 `external-inline.yaml` 的内容并确认。
3. 导入后即可在集群列表中自由切换宿主集群与各个外部集群。

> 提示：外部集群中如未内嵌 Token 或客户端证书，导入后进入该集群时可在 Headlamp 登录页直接填写该外部集群对应的 Bearer Token。

## 四、常见问题排查

| 现象 | 原因与处理 |
| --- | --- |
| 导入内网外部集群时提示被目标策略拒绝（destination denied） | 确认已设置 `config.dynamicClusterAllowedNetworks`（或 `-dynamic-cluster-allowed-networks`）包含目标 API Server 的 IP/CIDR，且 Headlamp Pod 所在节点网络可达该地址。 |
| 外部集群 API Server 端口不是 `443`/`6443` 无法连接 | 在 `config.dynamicClusterAllowedPorts`（或 `-dynamic-cluster-allowed-ports`）中放行对应端口或端口段。 |
| 导入或访问外部集群返回 `401` | 需先登录宿主集群 `main`（不能匿名使用动态集群），确认宿主集群登录未过期，并核对外部集群 kubeconfig 内的凭证是否有效。 |
| 上传 kubeconfig 报错不允许文件引用或 exec 插件 | 在共享 `-in-cluster` 模式下禁止引用 Pod 本地路径与外部命令，请使用 `kubectl config view --flatten` 生成内联 `certificate-authority-data` 及内联 `token` 或 `client-certificate-data`/`client-key-data`。 |
| 更新 Secret 后外部集群未生效 | 确认挂载方式为目录挂载（`/headlamp/kubeconfigs`）且**未使用 `subPath`**；Kubernetes 同步 Secret 挂载通常需要数十秒。 |
