// SPDX-FileCopyrightText: 2025 2025 INDUSTRIA DE DISEÑO TEXTIL S.A. (INDITEX S.A.)
// SPDX-FileContributor: enriqueavi@inditex.com
//
// SPDX-License-Identifier: Apache-2.0

package v1alphav1

import (
	"context"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

var _ = Describe("PodCustomDefaulter Webhook", func() {
	var defaulter *PodCustomDefaulter

	BeforeEach(func() {
		defaulter = &PodCustomDefaulter{}
		defaulter.InjectClient(k8sClient)
		defaulter.InjectRecorder(recorder)
	})

	Context("Defaulting webhook", func() {
		It("Should apply overcommit defaults AND smart scheduling to a Pod", func() {
			// Create a sample Pod object
			pod := &corev1.Pod{
				ObjectMeta: metav1.ObjectMeta{
					Name:      "test-pod",
					Namespace: "default",
					Labels: map[string]string{
						"inditex.com/overcommit-class": "default-overcommitclass",
					},
				},
				Spec: corev1.PodSpec{
					Containers: []corev1.Container{
						{
							Name:  "test-container",
							Image: "nginx",
							Resources: corev1.ResourceRequirements{
								Limits: corev1.ResourceList{
									corev1.ResourceCPU:    resource.MustParse("2"),
									corev1.ResourceMemory: resource.MustParse("2Gi"),
								},
								// Requests may be empty; Overcommit will fill them.
							},
						},
					},
				},
			}

			// Call the Default method
			err := defaulter.Default(context.TODO(), pod)
			Expect(err).NotTo(HaveOccurred())

			// Adjust these values if your OvercommitClass in tests uses other ratios.
			expectedRequests := corev1.ResourceList{
				corev1.ResourceCPU:    resource.MustParse("500m"),
				corev1.ResourceMemory: resource.MustParse("512Mi"),
			}

			actualRequests := pod.Spec.Containers[0].Resources.Requests

			Expect(actualRequests[corev1.ResourceCPU].Equal(expectedRequests[corev1.ResourceCPU])).To(BeTrue())
			Expect(actualRequests[corev1.ResourceMemory].Equal(expectedRequests[corev1.ResourceMemory])).To(BeTrue())

			Expect(pod.Labels["workload_type"]).To(Equal("cpu_intensive"))
			Expect(pod.Labels["perf"]).To(Equal("best_performance"))
			Expect(pod.Labels["latency"]).To(Equal("best_latency"))
			Expect(pod.Labels["io"]).To(Equal("moderate_io"))
			Expect(pod.Labels["throughput"]).To(Equal("moderate_throughput"))
			Expect(pod.Labels["cost_sensitivity"]).To(Equal("low"))

			Expect(pod.Spec.Affinity).NotTo(BeNil())
			Expect(pod.Spec.Affinity.NodeAffinity).NotTo(BeNil())

			prefs := pod.Spec.Affinity.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution
			Expect(prefs).NotTo(BeEmpty())

			foundBaremetal := false
			foundKVM := false

			for _, p := range prefs {
				for _, me := range p.Preference.MatchExpressions {
					if me.Key == "node_type" {
						if containsString(me.Values, "baremetal") {
							foundBaremetal = true
						}
						if containsString(me.Values, "kvm") {
							foundKVM = true
						}
					}
				}
			}

			Expect(foundBaremetal).To(BeTrue())
			Expect(foundKVM).To(BeTrue())
		})

		It("Should fail if the object is not a Pod", func() {
			nonPod := &corev1.Service{}

			err := defaulter.Default(context.TODO(), nonPod)
			Expect(err).To(HaveOccurred())
			Expect(err.Error()).To(ContainSubstring("expected a Pod object but got"))
		})
	})
})

func containsString(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
