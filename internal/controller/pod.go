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
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"

	forwardv1alpha1 "redbeard.team/forward/api/v1alpha1"
)

const (
	socatImage    = "alpine/socat:1.8.1.3"
	containerName = "mapport"

	managedByLabel = "app.kubernetes.io/managed-by"
	managedByValue = "forward"

	// nonRootID matches the nonroot user of the manager image.
	nonRootID = 65532

	probeTimeoutSeconds = 5
)

// hostPattern mirrors the CRD validation. The host ends up inside a socat address, where characters
// such as ':' and ',' carry meaning, and objects stored before the CRD had validation can still reach us.
var hostPattern = regexp.MustCompile(`^[a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?$`)

func podNameFor(cr *forwardv1alpha1.MapPort) string {
	return "forward-" + cr.Name + "-pod"
}

func newPodForCR(cr *forwardv1alpha1.MapPort) (*corev1.Pod, error) {
	host, port := cr.Spec.Host, strconv.Itoa(cr.Spec.Port)
	if !hostPattern.MatchString(host) {
		return nil, fmt.Errorf("invalid host %q: must be a DNS name or an IPv4 address", host)
	}
	if cr.Spec.Port < 1 || cr.Spec.Port > 65535 {
		return nil, fmt.Errorf("invalid port %d: must be between 1 and 65535", cr.Spec.Port)
	}

	var command, probeCommand []string
	var protocol corev1.Protocol
	switch strings.ToLower(cr.Spec.Protocol) {
	case "tcp":
		protocol = corev1.ProtocolTCP
		command = []string{"socat", "-d", "-d",
			"tcp-listen:" + port + ",fork,reuseaddr", "tcp-connect:" + host + ":" + port}
		probeCommand = []string{"nc", "-z", "-w", "3", host, port}
	case "udp":
		protocol = corev1.ProtocolUDP
		command = []string{"socat", "-d", "-d",
			"UDP4-RECVFROM:" + port + ",fork,reuseaddr", "UDP4-SENDTO:" + host + ":" + port}
		probeCommand = []string{"nc", "-u", "-z", "-w", "3", host, port}
	default:
		return nil, fmt.Errorf("unsupported protocol %q: must be tcp or udp", cr.Spec.Protocol)
	}

	var livenessProbe *corev1.Probe
	if cr.Spec.LivenessProbe {
		livenessProbe = &corev1.Probe{
			Exec:           &corev1.ExecAction{Command: probeCommand},
			TimeoutSeconds: probeTimeoutSeconds,
		}
	}

	return &corev1.Pod{
		Name:      podNameFor(cr),
		Namespace: cr.Namespace,
		Labels: map[string]string{
			"app":          cr.Name,
			managedByLabel: managedByValue,
		},
		Spec: corev1.PodSpec{
			AutomountServiceAccountToken: new(false),
			SecurityContext: &corev1.PodSecurityContext{
				RunAsNonRoot:   new(true),
				RunAsUser:      new(int64(nonRootID)),
				RunAsGroup:     new(int64(nonRootID)),
				SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
				// Lets the non-root user listen on ports below 1024.
				Sysctls: []corev1.Sysctl{{Name: "net.ipv4.ip_unprivileged_port_start", Value: "0"}},
			},
			Containers: []corev1.Container{{
				Name:          containerName,
				Image:         socatImage,
				Command:       command,
				Ports:         []corev1.ContainerPort{{ContainerPort: int32(cr.Spec.Port), Protocol: protocol}},
				LivenessProbe: livenessProbe,
				SecurityContext: &corev1.SecurityContext{
					AllowPrivilegeEscalation: new(false),
					ReadOnlyRootFilesystem:   new(true),
					Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
				},
			}},
			RestartPolicy: corev1.RestartPolicyOnFailure,
		},
	}, nil
}

// podIsCurrent compares only the fields derived from the MapPort, since the API server and admission
// webhooks fill in or change others.
func podIsCurrent(found, desired *corev1.Pod) bool {
	i := slices.IndexFunc(found.Spec.Containers, func(c corev1.Container) bool { return c.Name == containerName })
	if i < 0 {
		return false
	}
	current, want := found.Spec.Containers[i], desired.Spec.Containers[0]
	return slices.Equal(current.Command, want.Command) &&
		slices.Equal(probeCommandOf(current), probeCommandOf(want))
}

func probeCommandOf(c corev1.Container) []string {
	if c.LivenessProbe == nil || c.LivenessProbe.Exec == nil {
		return nil
	}
	return c.LivenessProbe.Exec.Command
}

func phaseForPod(pod *corev1.Pod) string {
	switch pod.Status.Phase {
	case corev1.PodFailed, corev1.PodSucceeded:
		return forwardv1alpha1.PhaseFailed
	case corev1.PodRunning:
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady && condition.Status == corev1.ConditionTrue {
				return forwardv1alpha1.PhaseRunning
			}
		}
	}
	return forwardv1alpha1.PhasePending
}
