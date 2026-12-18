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
	"context"
	"fmt"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/kubernetes"
)

// DeployResult summarizes Kubernetes resources created or updated during release.
type DeployResult struct {
	DeploymentName string
	ServiceName    string
	PullSecretName string
}

// DeployWorkload creates or updates a Kubernetes Deployment (and optionally a
// docker-registry ImagePullSecret and Service) using the caller's Kubernetes client.
func DeployWorkload(
	ctx context.Context,
	clientset kubernetes.Interface,
	targetReg RegistryConfig,
	imageRef string,
	opts DeployOptions,
	logf func(format string, args ...any),
) (*DeployResult, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()

	ns := strings.TrimSpace(opts.Namespace)
	appName := strings.TrimSpace(opts.AppName)
	replicas := opts.Replicas
	if replicas == 0 {
		replicas = 1
	}
	containerPort := opts.ContainerPort
	if containerPort <= 0 {
		containerPort = 8080
	}

	pullPolicy := corev1.PullPolicy(strings.TrimSpace(opts.ImagePullPolicy))
	if pullPolicy != corev1.PullAlways && pullPolicy != corev1.PullIfNotPresent && pullPolicy != corev1.PullNever {
		pullPolicy = corev1.PullAlways
	}

	result := &DeployResult{DeploymentName: appName}

	// 1. Optional ImagePullSecret creation/update from target registry credentials.
	pullSecretName := strings.TrimSpace(opts.ImagePullSecretName)
	if opts.CreatePullSecret && (targetReg.Username != "" || targetReg.Password != "") {
		if pullSecretName == "" {
			pullSecretName = fmt.Sprintf("%s-regcred", appName)
		}
		if err := upsertImagePullSecret(ctx, clientset, ns, pullSecretName, targetReg); err != nil {
			return nil, fmt.Errorf("creating/updating imagePullSecret %q: %w", pullSecretName, err)
		}
		logf("已创建/更新镜像拉取密钥 Secret：%s/%s", ns, pullSecretName)
	}
	result.PullSecretName = pullSecretName

	// 2. Build resource requirements.
	resources, err := parseResourceRequirements(opts)
	if err != nil {
		return nil, err
	}

	envVars := make([]corev1.EnvVar, 0, len(opts.Env))
	for _, e := range opts.Env {
		if strings.TrimSpace(e.Name) != "" {
			envVars = append(envVars, corev1.EnvVar{Name: strings.TrimSpace(e.Name), Value: e.Value})
		}
	}

	// 3. Create or update Deployment.
	deploymentsClient := clientset.AppsV1().Deployments(ns)
	existing, getErr := deploymentsClient.Get(ctx, appName, metav1.GetOptions{})
	redeployTS := time.Now().UTC().Format(time.RFC3339)

	if getErr != nil && !apierrors.IsNotFound(getErr) {
		return nil, fmt.Errorf("checking existing deployment %s/%s: %w", ns, appName, getErr)
	}

	if apierrors.IsNotFound(getErr) {
		labels := map[string]string{
			"app.kubernetes.io/name":       appName,
			"app.kubernetes.io/managed-by": "headlamp-devops",
		}
		var pullSecrets []corev1.LocalObjectReference
		if pullSecretName != "" {
			pullSecrets = append(pullSecrets, corev1.LocalObjectReference{Name: pullSecretName})
		}

		dep := &appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{
				Name:      appName,
				Namespace: ns,
				Labels:    labels,
			},
			Spec: appsv1.DeploymentSpec{
				Replicas: &replicas,
				Selector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app.kubernetes.io/name": appName},
				},
				Template: corev1.PodTemplateSpec{
					ObjectMeta: metav1.ObjectMeta{
						Labels: labels,
						Annotations: map[string]string{
							"headlamp.dev/redeployedAt": redeployTS,
						},
					},
					Spec: corev1.PodSpec{
						ImagePullSecrets: pullSecrets,
						Containers: []corev1.Container{
							{
								Name:            appName,
								Image:           imageRef,
								ImagePullPolicy: pullPolicy,
								Ports: []corev1.ContainerPort{
									{Name: "http", ContainerPort: containerPort, Protocol: corev1.ProtocolTCP},
								},
								Env:       envVars,
								Resources: resources,
							},
						},
					},
				},
			},
		}

		if _, err := deploymentsClient.Create(ctx, dep, metav1.CreateOptions{}); err != nil {
			return nil, fmt.Errorf("creating deployment %s/%s: %w", ns, appName, err)
		}
		logf("已新建 Deployment：%s/%s（镜像：%s，副本数：%d）", ns, appName, imageRef, replicas)
	} else {
		updated := existing.DeepCopy()
		updated.Spec.Replicas = &replicas
		if updated.Spec.Template.Annotations == nil {
			updated.Spec.Template.Annotations = map[string]string{}
		}
		updated.Spec.Template.Annotations["headlamp.dev/redeployedAt"] = redeployTS

		if pullSecretName != "" && !hasPullSecret(updated.Spec.Template.Spec.ImagePullSecrets, pullSecretName) {
			updated.Spec.Template.Spec.ImagePullSecrets = append(
				updated.Spec.Template.Spec.ImagePullSecrets,
				corev1.LocalObjectReference{Name: pullSecretName},
			)
		}

		if len(updated.Spec.Template.Spec.Containers) == 0 {
			updated.Spec.Template.Spec.Containers = []corev1.Container{{Name: appName}}
		}
		c := &updated.Spec.Template.Spec.Containers[0]
		c.Image = imageRef
		c.ImagePullPolicy = pullPolicy
		if len(envVars) > 0 {
			c.Env = envVars
		}
		if opts.ContainerPort > 0 {
			c.Ports = []corev1.ContainerPort{
				{Name: "http", ContainerPort: containerPort, Protocol: corev1.ProtocolTCP},
			}
		}
		if len(resources.Requests) > 0 || len(resources.Limits) > 0 {
			c.Resources = resources
		}

		if _, err := deploymentsClient.Update(ctx, updated, metav1.UpdateOptions{}); err != nil {
			return nil, fmt.Errorf("updating deployment %s/%s: %w", ns, appName, err)
		}
		logf("已滚动更新 Deployment：%s/%s（镜像：%s，副本数：%d）", ns, appName, imageRef, replicas)
	}

	// 4. Optional Service creation/update.
	if opts.CreateService {
		svcPort := opts.ServicePort
		if svcPort <= 0 {
			svcPort = containerPort
		}
		svcType := corev1.ServiceTypeClusterIP
		if strings.EqualFold(opts.ServiceType, string(corev1.ServiceTypeNodePort)) {
			svcType = corev1.ServiceTypeNodePort
		}

		selector := map[string]string{"app.kubernetes.io/name": appName}
		if getErr == nil && existing.Spec.Selector != nil && len(existing.Spec.Selector.MatchLabels) > 0 {
			selector = existing.Spec.Selector.MatchLabels
		}

		if err := upsertService(ctx, clientset, ns, appName, selector, svcType, svcPort, containerPort, opts.NodePort); err != nil {
			return nil, fmt.Errorf("creating/updating service %s/%s: %w", ns, appName, err)
		}
		result.ServiceName = appName
		logf("已创建/更新 Service：%s/%s（类型：%s，端口：%d -> %d）", ns, appName, svcType, svcPort, containerPort)
	}

	return result, nil
}

func upsertImagePullSecret(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace, name string,
	reg RegistryConfig,
) error {
	dockerCfg, err := buildDockerConfigJSON(nil, reg)
	if err != nil {
		return err
	}

	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels: map[string]string{
				"app.kubernetes.io/managed-by": "headlamp-devops",
			},
		},
		Type: corev1.SecretTypeDockerConfigJson,
		Data: map[string][]byte{
			corev1.DockerConfigJsonKey: dockerCfg,
		},
	}

	secretsClient := clientset.CoreV1().Secrets(namespace)
	existing, err := secretsClient.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		_, err = secretsClient.Create(ctx, secret, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}

	existing.Data = secret.Data
	_, err = secretsClient.Update(ctx, existing, metav1.UpdateOptions{})
	return err
}

func upsertService(
	ctx context.Context,
	clientset kubernetes.Interface,
	namespace, name string,
	selector map[string]string,
	svcType corev1.ServiceType,
	servicePort, targetPort, nodePort int32,
) error {
	port := corev1.ServicePort{
		Name:       "http",
		Protocol:   corev1.ProtocolTCP,
		Port:       servicePort,
		TargetPort: intstr.FromInt32(targetPort),
	}
	if svcType == corev1.ServiceTypeNodePort && nodePort > 0 {
		port.NodePort = nodePort
	}

	svcClient := clientset.CoreV1().Services(namespace)
	existing, err := svcClient.Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		svc := &corev1.Service{
			ObjectMeta: metav1.ObjectMeta{
				Name:      name,
				Namespace: namespace,
				Labels: map[string]string{
					"app.kubernetes.io/name":       name,
					"app.kubernetes.io/managed-by": "headlamp-devops",
				},
			},
			Spec: corev1.ServiceSpec{
				Type:     svcType,
				Selector: selector,
				Ports:    []corev1.ServicePort{port},
			},
		}
		_, err = svcClient.Create(ctx, svc, metav1.CreateOptions{})
		return err
	}
	if err != nil {
		return err
	}

	updated := existing.DeepCopy()
	updated.Spec.Type = svcType
	updated.Spec.Selector = selector
	updated.Spec.Ports = []corev1.ServicePort{port}
	_, err = svcClient.Update(ctx, updated, metav1.UpdateOptions{})
	return err
}

func parseResourceRequirements(opts DeployOptions) (corev1.ResourceRequirements, error) {
	req := corev1.ResourceRequirements{}

	if v := strings.TrimSpace(opts.CPURequest); v != "" {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return req, fmt.Errorf("invalid cpuRequest %q: %w", v, err)
		}
		if req.Requests == nil {
			req.Requests = corev1.ResourceList{}
		}
		req.Requests[corev1.ResourceCPU] = q
	}
	if v := strings.TrimSpace(opts.MemoryRequest); v != "" {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return req, fmt.Errorf("invalid memoryRequest %q: %w", v, err)
		}
		if req.Requests == nil {
			req.Requests = corev1.ResourceList{}
		}
		req.Requests[corev1.ResourceMemory] = q
	}
	if v := strings.TrimSpace(opts.CPULimit); v != "" {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return req, fmt.Errorf("invalid cpuLimit %q: %w", v, err)
		}
		if req.Limits == nil {
			req.Limits = corev1.ResourceList{}
		}
		req.Limits[corev1.ResourceCPU] = q
	}
	if v := strings.TrimSpace(opts.MemoryLimit); v != "" {
		q, err := resource.ParseQuantity(v)
		if err != nil {
			return req, fmt.Errorf("invalid memoryLimit %q: %w", v, err)
		}
		if req.Limits == nil {
			req.Limits = corev1.ResourceList{}
		}
		req.Limits[corev1.ResourceMemory] = q
	}

	return req, nil
}

func hasPullSecret(list []corev1.LocalObjectReference, name string) bool {
	for _, s := range list {
		if s.Name == name {
			return true
		}
	}
	return false
}
