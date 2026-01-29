// SPDX-FileCopyrightText: 2025 2025 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: [enriqueavi@inditex.com](mailto:enriqueavi@inditex.com)
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"context"
	"fmt"

	overcommit "github.com/InditexTech/k8s-overcommit-operator/pkg/overcommit"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/webhook"
)

// nolint:unused
// log is for logging in this package.
var podlog = logf.Log.WithName("webhook")

// PodCustomDefaulter struct is responsible for setting default values on the custom resource of the Kind Pod.
type PodCustomDefaulter struct {
	Recorder record.EventRecorder
	Client   client.Client
}

func (d *PodCustomDefaulter) InjectRecorder(r record.EventRecorder) {
	d.Recorder = r
}

func (d *PodCustomDefaulter) InjectClient(c client.Client) {
	d.Client = c
}

var _ webhook.CustomDefaulter = &PodCustomDefaulter{}

// Default implements webhook.CustomDefaulter so a webhook will be registered for the Kind Pod.
func (d *PodCustomDefaulter) Default(ctx context.Context, obj runtime.Object) error {
	pod, ok := obj.(*corev1.Pod)
	if !ok {
		return fmt.Errorf("expected a Pod object but got %T", obj)
	}

	// apply overcommit so requests are calculated from limits.
	overcommit.Overcommit(pod, d.Recorder, d.Client)

	// classify workload based on final requests and add labels + node affinity.
	profile := classifyWorkload(pod)
	applyPlacementProfile(pod, profile)

	return nil
}

// +kubebuilder:webhook:path=/mutate--v1-pod,mutating=true,failurePolicy=ignore,sideEffects=None,groups="",resources=pods,verbs=create;update,versions=v1,name=mutating-pod-v1.overcommit.inditex.dev,admissionReviewVersions=v1
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch

// SetupPodWebhookWithManager registers the webhook for Pod in the manager.
func SetupPodWebhookWithManager(mgr ctrl.Manager) error {
	defaulter := &PodCustomDefaulter{}
	defaulter.InjectRecorder(mgr.GetEventRecorderFor("pod-defaulter"))
	defaulter.InjectClient(mgr.GetClient())
	return ctrl.NewWebhookManagedBy(mgr).
		For(&corev1.Pod{}).
		WithDefaulter(defaulter).
		Complete()
}

type WorkloadProfile struct {
	WorkloadType    string
	CostSensitivity string
}

func classifyWorkload(pod *corev1.Pod) WorkloadProfile {
	var totalCPUm int64
	var totalMemBytes int64

	for _, c := range pod.Spec.Containers {
		if cpuQty, ok := c.Resources.Requests[corev1.ResourceCPU]; ok {
			totalCPUm += cpuQty.MilliValue()
		}
		if memQty, ok := c.Resources.Requests[corev1.ResourceMemory]; ok {
			totalMemBytes += memQty.Value()
		}
	}

	cpuHigh := totalCPUm >= 1500
	memQty := *resource.NewQuantity(totalMemBytes, resource.BinarySI)
	memModerate := memQty.Cmp(resource.MustParse("512Mi")) >= 0 &&
		memQty.Cmp(resource.MustParse("4Gi")) <= 0

	if cpuHigh && memModerate {
		return WorkloadProfile{
			WorkloadType:    "cpu_intensive",
			CostSensitivity: "low",
		}
	}

	return WorkloadProfile{
		WorkloadType:    "io_intensive",
		CostSensitivity: "medium",
	}
}

func applyPlacementProfile(pod *corev1.Pod, p WorkloadProfile) {
	if pod.Labels == nil {
		pod.Labels = map[string]string{}
	}

	switch p.WorkloadType {
	case "cpu_intensive":
		pod.Labels["workload_type"] = "cpu_intensive"
		pod.Labels["perf"] = "best_performance"
		pod.Labels["latency"] = "best_latency"
		pod.Labels["io"] = "moderate_io"
		pod.Labels["throughput"] = "moderate_throughput"
		pod.Labels["cost_sensitivity"] = p.CostSensitivity

		ensureNodeAffinity(pod, []weightedPref{
			{weight: 80, key: "node_type", values: []string{"baremetal"}},
			{weight: 20, key: "node_type", values: []string{"kvm"}},
		})

	case "io_intensive":
		pod.Labels["workload_type"] = "io_intensive"
		pod.Labels["perf"] = "good_performance"
		pod.Labels["latency"] = "moderate_latency"
		pod.Labels["io"] = "best_io"
		pod.Labels["throughput"] = "best_throughput"
		pod.Labels["cost_sensitivity"] = p.CostSensitivity

		ensureNodeAffinity(pod, []weightedPref{
			{weight: 80, key: "node_type", values: []string{"baremetal"}},
			{weight: 20, key: "node_type", values: []string{"kvm"}},
		})
	}
}

type weightedPref struct {
	weight int32
	key    string
	values []string
}

func ensureNodeAffinity(pod *corev1.Pod, prefs []weightedPref) {
	if pod.Spec.Affinity == nil {
		pod.Spec.Affinity = &corev1.Affinity{}
	}
	if pod.Spec.Affinity.NodeAffinity == nil {
		pod.Spec.Affinity.NodeAffinity = &corev1.NodeAffinity{}
	}

	for _, p := range prefs {
		term := corev1.PreferredSchedulingTerm{
			Weight: p.weight,
			Preference: corev1.NodeSelectorTerm{
				MatchExpressions: []corev1.NodeSelectorRequirement{
					{
						Key:      p.key,
						Operator: corev1.NodeSelectorOpIn,
						Values:   p.values,
					},
				},
			},
		}
		pod.Spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution =
			append(pod.Spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution, term)
	}
}
