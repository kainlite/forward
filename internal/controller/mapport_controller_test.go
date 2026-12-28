/*
Copyright 2024.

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

package controller

import (
	"strings"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"

	forwardv1alpha1 "redbeard.team/forward/api/v1alpha1"
)

// These specs run against a real API server with the manager running, so they cover the CRD validation,
// the watches and the cache configuration. There is no kubelet, so pod status is set by hand.
var _ = Describe("MapPort Controller", func() {
	const timeout = 10 * time.Second

	var namespace string

	BeforeEach(func() {
		ns := &corev1.Namespace{GenerateName: "mapport-"}
		Expect(k8sClient.Create(ctx, ns)).To(Succeed())
		namespace = ns.Name
	})

	newMapPort := func(name string) *forwardv1alpha1.MapPort {
		cr := mapPort("tcp", "example.com", 443, false)
		cr.Name, cr.Namespace = name, namespace
		return cr
	}

	getPod := func(g Gomega, cr *forwardv1alpha1.MapPort) *corev1.Pod {
		pod := &corev1.Pod{}
		key := client.ObjectKey{Namespace: namespace, Name: "forward-" + cr.Name + "-pod"}
		g.Expect(k8sClient.Get(ctx, key, pod)).To(Succeed())
		return pod
	}

	expectPod := func(cr *forwardv1alpha1.MapPort) *corev1.Pod {
		GinkgoHelper()
		var pod *corev1.Pod
		Eventually(func(g Gomega) { pod = getPod(g, cr) }, timeout).Should(Succeed())
		return pod
	}

	expectPhase := func(cr *forwardv1alpha1.MapPort, phase string) {
		GinkgoHelper()
		Eventually(func(g Gomega) {
			current := &forwardv1alpha1.MapPort{}
			g.Expect(k8sClient.Get(ctx, client.ObjectKeyFromObject(cr), current)).To(Succeed())
			g.Expect(current.Status.Phase).To(Equal(phase))
		}, timeout).Should(Succeed())
	}

	setPodStatus := func(pod *corev1.Pod, phase corev1.PodPhase, ready corev1.ConditionStatus) {
		GinkgoHelper()
		pod.Status.Phase = phase
		pod.Status.Conditions = []corev1.PodCondition{{Type: corev1.PodReady, Status: ready}}
		Expect(k8sClient.Status().Update(ctx, pod)).To(Succeed())
	}

	It("creates an owned pod and follows its state", func() {
		cr := newMapPort("follow")
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())

		pod := expectPod(cr)
		Expect(metav1.IsControlledBy(pod, cr)).To(BeTrue())
		expectPhase(cr, forwardv1alpha1.PhasePending)

		setPodStatus(pod, corev1.PodRunning, corev1.ConditionTrue)
		expectPhase(cr, forwardv1alpha1.PhaseRunning)

		setPodStatus(pod, corev1.PodFailed, corev1.ConditionFalse)
		expectPhase(cr, forwardv1alpha1.PhaseFailed)

		By("recovering once the failed pod is deleted")
		Expect(k8sClient.Delete(ctx, pod)).To(Succeed())
		Eventually(func(g Gomega) {
			g.Expect(getPod(g, cr).UID).NotTo(Equal(pod.UID))
		}, timeout).Should(Succeed())
		expectPhase(cr, forwardv1alpha1.PhasePending)
	})

	It("replaces the pod when the spec changes", func() {
		cr := newMapPort("change")
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())
		original := expectPod(cr)

		patch := client.MergeFrom(cr.DeepCopy())
		cr.Spec.Host = "example.org"
		Expect(k8sClient.Patch(ctx, cr, patch)).To(Succeed())

		Eventually(func(g Gomega) {
			pod := getPod(g, cr)
			g.Expect(pod.UID).NotTo(Equal(original.UID))
			g.Expect(pod.Spec.Containers[0].Command).To(ContainElement("tcp-connect:example.org:443"))
		}, timeout).Should(Succeed())
	})

	It("does not take over a pod it did not create", func() {
		cr := newMapPort("foreign")
		foreign := &corev1.Pod{
			Name: podNameFor(cr), Namespace: namespace,
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: "app", Image: "example.com/app"}}},
		}
		Expect(k8sClient.Create(ctx, foreign)).To(Succeed())
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())

		expectPhase(cr, forwardv1alpha1.PhasePending)
		Consistently(func(g Gomega) {
			pod := getPod(g, cr)
			g.Expect(pod.UID).To(Equal(foreign.UID))
			g.Expect(pod.OwnerReferences).To(BeEmpty())
		}, time.Second).Should(Succeed())
	})

	It("stops creating pods once the namespace is being deleted", func() {
		cr := newMapPort("terminating")
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())
		pod := expectPod(cr)

		ns := &corev1.Namespace{}
		Expect(k8sClient.Get(ctx, client.ObjectKey{Name: namespace}, ns)).To(Succeed())
		Expect(k8sClient.Delete(ctx, ns)).To(Succeed())
		Expect(k8sClient.Delete(ctx, pod)).To(Succeed())

		reconciler := &MapPortReconciler{Client: k8sClient, Scheme: k8sClient.Scheme()}
		Eventually(func(g Gomega) {
			g.Expect(apierrors.IsNotFound(k8sClient.Get(ctx, client.ObjectKeyFromObject(pod), pod))).To(BeTrue())
			_, err := reconciler.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(cr)})
			g.Expect(err).NotTo(HaveOccurred())
		}, timeout).Should(Succeed())
	})

	It("accepts a manifest without liveness_probe", func() {
		manifest := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "forward.redbeard.team/v1alpha1",
			"kind":       "MapPort",
			"metadata":   map[string]any{"name": "defaults", "namespace": namespace},
			"spec":       map[string]any{"host": "10.244.0.8", "port": int64(8000), "protocol": "tcp"},
		}}
		Expect(k8sClient.Create(ctx, manifest)).To(Succeed())
		pod := expectPod(&forwardv1alpha1.MapPort{Name: "defaults"})
		Expect(pod.Spec.Containers[0].LivenessProbe).To(BeNil())
	})

	DescribeTable("rejects invalid specs",
		func(change func(*forwardv1alpha1.MapPort), message string) {
			cr := newMapPort("invalid")
			change(cr)
			err := k8sClient.Create(ctx, cr)
			Expect(apierrors.IsInvalid(err)).To(BeTrue(), "got: %v", err)
			Expect(err).To(MatchError(ContainSubstring(message)))
		},
		Entry("unsupported protocol", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Protocol = "sctp" }, "spec.protocol"),
		Entry("missing protocol", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Protocol = "" }, "spec.protocol"),
		Entry("missing host", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Host = "" }, "spec.host"),
		Entry("host with socat options", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Host = "a:1,bind=b" }, "spec.host"),
		Entry("missing port", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Port = 0 }, "spec.port"),
		Entry("port out of range", func(cr *forwardv1alpha1.MapPort) { cr.Spec.Port = 65536 }, "spec.port"),
		Entry("name too long for a label", func(cr *forwardv1alpha1.MapPort) { cr.Name = strings.Repeat("a", 64) },
			"at most 63 characters"),
	)
})
