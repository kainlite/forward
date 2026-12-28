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
	"slices"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	forwardv1alpha1 "redbeard.team/forward/api/v1alpha1"
)

func mapPort(protocol, host string, port int, probe bool) *forwardv1alpha1.MapPort {
	return &forwardv1alpha1.MapPort{
		Name: "db", Namespace: "apps",
		Spec: forwardv1alpha1.MapPortSpec{Protocol: protocol, Host: host, Port: port, LivenessProbe: probe},
	}
}

func TestNewPodForCR(t *testing.T) {
	tests := map[string]struct {
		cr        *forwardv1alpha1.MapPort
		command   string
		probe     string
		transport corev1.Protocol
	}{
		"tcp": {
			cr:        mapPort("tcp", "10.0.0.8", 5432, false),
			command:   "socat -d -d tcp-listen:5432,fork,reuseaddr tcp-connect:10.0.0.8:5432",
			transport: corev1.ProtocolTCP,
		},
		"tcp with probe": {
			cr:        mapPort("TCP", "db.internal", 443, true),
			command:   "socat -d -d tcp-listen:443,fork,reuseaddr tcp-connect:db.internal:443",
			probe:     "nc -z -w 3 db.internal 443",
			transport: corev1.ProtocolTCP,
		},
		"udp with probe": {
			cr:        mapPort("Udp", "dns.internal", 53, true),
			command:   "socat -d -d UDP4-RECVFROM:53,fork,reuseaddr UDP4-SENDTO:dns.internal:53",
			probe:     "nc -u -z -w 3 dns.internal 53",
			transport: corev1.ProtocolUDP,
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			pod, err := newPodForCR(tt.cr)
			if err != nil {
				t.Fatal(err)
			}
			if pod.Name != "forward-db-pod" || pod.Namespace != "apps" || pod.Labels["app"] != "db" {
				t.Errorf("unexpected metadata: %+v", pod.ObjectMeta)
			}
			container := pod.Spec.Containers[0]
			if got := strings.Join(container.Command, " "); got != tt.command {
				t.Errorf("command = %q, want %q", got, tt.command)
			}
			if got := strings.Join(probeCommandOf(container), " "); got != tt.probe {
				t.Errorf("probe = %q, want %q", got, tt.probe)
			}
			if got := container.Ports[0]; int(got.ContainerPort) != tt.cr.Spec.Port || got.Protocol != tt.transport {
				t.Errorf("unexpected port: %+v", got)
			}
		})
	}
}

func TestNewPodForCRRejectsInvalidSpecs(t *testing.T) {
	tests := map[string]*forwardv1alpha1.MapPort{
		"unsupported protocol": mapPort("sctp", "example.com", 80, false),
		"empty protocol":       mapPort("", "example.com", 80, false),
		"empty host":           mapPort("tcp", "", 80, false),
		"host with option":     mapPort("tcp", "example.com:22,bind=0.0.0.0", 80, false),
		"host with argument":   mapPort("tcp", "example.com -lf/tmp/x", 80, false),
		"host like a flag":     mapPort("tcp", "-e", 80, false),
		"host with newline":    mapPort("tcp", "example.com\n", 80, false),
		"port zero":            mapPort("tcp", "example.com", 0, false),
		"port too high":        mapPort("tcp", "example.com", 65536, false),
	}
	for name, cr := range tests {
		t.Run(name, func(t *testing.T) {
			if pod, err := newPodForCR(cr); err == nil {
				t.Errorf("expected an error, got command %v", pod.Spec.Containers[0].Command)
			}
		})
	}
}

func TestPodIsCurrent(t *testing.T) {
	build := func(cr *forwardv1alpha1.MapPort) *corev1.Pod {
		pod, err := newPodForCR(cr)
		if err != nil {
			t.Fatal(err)
		}
		return pod
	}
	desired := build(mapPort("tcp", "example.com", 80, true))

	withSidecar := desired.DeepCopy()
	withSidecar.Spec.Containers = slices.Insert(withSidecar.Spec.Containers, 0, corev1.Container{Name: "proxy"})
	if !podIsCurrent(withSidecar, desired) {
		t.Error("an injected sidecar must not cause a replacement")
	}

	for name, changed := range map[string]*corev1.Pod{
		"host":         build(mapPort("tcp", "example.org", 80, true)),
		"port":         build(mapPort("tcp", "example.com", 81, true)),
		"protocol":     build(mapPort("udp", "example.com", 80, true)),
		"probe":        build(mapPort("tcp", "example.com", 80, false)),
		"no container": {},
	} {
		if podIsCurrent(changed, desired) {
			t.Errorf("a different %s must cause a replacement", name)
		}
	}
}

func TestPhaseForPod(t *testing.T) {
	ready := []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}
	notReady := []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionFalse}}
	tests := []struct {
		status corev1.PodStatus
		want   string
	}{
		{corev1.PodStatus{}, forwardv1alpha1.PhasePending},
		{corev1.PodStatus{Phase: corev1.PodPending}, forwardv1alpha1.PhasePending},
		{corev1.PodStatus{Phase: corev1.PodRunning, Conditions: notReady}, forwardv1alpha1.PhasePending},
		{corev1.PodStatus{Phase: corev1.PodRunning, Conditions: ready}, forwardv1alpha1.PhaseRunning},
		{corev1.PodStatus{Phase: corev1.PodSucceeded}, forwardv1alpha1.PhaseFailed},
		{corev1.PodStatus{Phase: corev1.PodFailed}, forwardv1alpha1.PhaseFailed},
	}
	for _, tt := range tests {
		if got := phaseForPod(&corev1.Pod{Status: tt.status}); got != tt.want {
			t.Errorf("phaseForPod(%+v) = %s, want %s", tt.status, got, tt.want)
		}
	}
}
