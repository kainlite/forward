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
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	forwardv1alpha1 "redbeard.team/forward/api/v1alpha1"
)

// MapPortReconciler reconciles a MapPort object
type MapPortReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

// CacheOptions limits the pod cache to the pods this operator creates, so its memory use does not
// grow with the number of pods in the cluster.
func CacheOptions() cache.Options {
	return cache.Options{
		ByObject: map[client.Object]cache.ByObject{
			&corev1.Pod{}: {Label: labels.SelectorFromSet(labels.Set{managedByLabel: managedByValue})},
		},
	}
}

// +kubebuilder:rbac:groups=forward.redbeard.team,resources=mapports,verbs=get;list;watch
// +kubebuilder:rbac:groups=forward.redbeard.team,resources=mapports/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=forward.redbeard.team,resources=mapports/finalizers,verbs=update
// +kubebuilder:rbac:groups="",resources=pods,verbs=get;list;watch;create;delete

// Reconcile makes sure each MapPort has one socat pod matching its spec, and reports that pod's state
// in the MapPort phase.
func (r *MapPortReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)

	instance := &forwardv1alpha1.MapPort{}
	if err := r.Get(ctx, req.NamespacedName, instance); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}
	if !instance.DeletionTimestamp.IsZero() {
		// The pod is removed by garbage collection through its owner reference.
		return ctrl.Result{}, nil
	}

	desired, err := newPodForCR(instance)
	if err != nil {
		// Retrying cannot fix an invalid spec, the next update triggers a reconcile.
		logger.Error(err, "Invalid MapPort spec")
		return ctrl.Result{}, r.setPhase(ctx, instance, forwardv1alpha1.PhaseFailed)
	}
	if err := controllerutil.SetControllerReference(instance, desired, r.Scheme); err != nil {
		return ctrl.Result{}, err
	}

	found := &corev1.Pod{}
	err = r.Get(ctx, client.ObjectKeyFromObject(desired), found)
	if apierrors.IsNotFound(err) {
		if err := r.setPhase(ctx, instance, forwardv1alpha1.PhasePending); err != nil {
			return ctrl.Result{}, err
		}
		if err := r.Create(ctx, desired); err != nil {
			if apierrors.HasStatusCause(err, corev1.NamespaceTerminatingCause) {
				return ctrl.Result{}, nil
			}
			return ctrl.Result{}, fmt.Errorf("creating pod %s: %w", desired.Name, err)
		}
		logger.Info("Pod created", "pod", desired.Name)
		return ctrl.Result{}, nil
	}
	if err != nil {
		return ctrl.Result{}, err
	}
	if !metav1.IsControlledBy(found, instance) {
		if err := r.setPhase(ctx, instance, forwardv1alpha1.PhasePending); err != nil {
			return ctrl.Result{}, err
		}
		return ctrl.Result{}, fmt.Errorf("pod %s exists but is not controlled by this MapPort", found.Name)
	}

	if !found.DeletionTimestamp.IsZero() {
		// The delete event triggers the reconcile that creates the replacement.
		return ctrl.Result{}, r.setPhase(ctx, instance, forwardv1alpha1.PhasePending)
	}
	if !podIsCurrent(found, desired) {
		// The container command is immutable, so a spec change needs a new pod.
		logger.Info("Spec changed, replacing pod", "pod", found.Name)
		if err := r.setPhase(ctx, instance, forwardv1alpha1.PhasePending); err != nil {
			return ctrl.Result{}, err
		}
		err := r.Delete(ctx, found, client.Preconditions{UID: &found.UID})
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	phase := phaseForPod(found)
	if phase == forwardv1alpha1.PhaseFailed {
		logger.Info("Pod terminated, delete it to start a new one",
			"pod", found.Name, "reason", found.Status.Reason, "message", found.Status.Message)
	}
	return ctrl.Result{}, r.setPhase(ctx, instance, phase)
}

func (r *MapPortReconciler) setPhase(ctx context.Context, instance *forwardv1alpha1.MapPort, phase string) error {
	if instance.Status.Phase == phase {
		return nil
	}
	base := instance.DeepCopy()
	instance.Status.Phase = phase
	return client.IgnoreNotFound(r.Status().Patch(ctx, instance, client.MergeFrom(base)))
}

// SetupWithManager sets up the controller with the Manager.
func (r *MapPortReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&forwardv1alpha1.MapPort{}).
		Owns(&corev1.Pod{}).
		Named("mapport").
		Complete(r)
}
