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

package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

const (
	// PhasePending means the forwarding pod does not exist yet or is not ready.
	PhasePending = "PENDING"
	// PhaseRunning means the forwarding pod is ready to accept connections.
	PhaseRunning = "RUNNING"
	// PhaseFailed means the spec is invalid or the forwarding pod terminated.
	PhaseFailed = "FAILED"
)

// MapPortSpec defines the desired state of MapPort.
type MapPortSpec struct {
	// Protocol to forward, tcp or udp (case-insensitive).
	// +required
	// +kubebuilder:validation:Pattern=`^([tT][cC][pP]|[uU][dD][pP])$`
	Protocol string `json:"protocol,omitempty"`

	// Port to connect to on the host. The forwarding pod listens on the same port.
	// +required
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int `json:"port,omitempty"`

	// Host is the DNS name or IPv4 address to forward to.
	// +required
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:Pattern=`^[a-zA-Z0-9]([a-zA-Z0-9._-]*[a-zA-Z0-9])?$`
	Host string `json:"host,omitempty"`

	// LivenessProbe restarts the forwarder when the host and port stop being reachable.
	// +optional
	// +kubebuilder:default=false
	LivenessProbe bool `json:"liveness_probe"`
}

// MapPortStatus defines the observed state of MapPort.
type MapPortStatus struct {
	// Phase is one of PENDING, RUNNING or FAILED.
	// +optional
	Phase string `json:"phase,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:printcolumn:name="Protocol",type=string,JSONPath=`.spec.protocol`
// +kubebuilder:printcolumn:name="Host",type=string,JSONPath=`.spec.host`
// +kubebuilder:printcolumn:name="Port",type=integer,JSONPath=`.spec.port`
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
// The name becomes the value of the pod's app label, which is limited to 63 characters.
// +kubebuilder:validation:XValidation:rule="self.metadata.name.size() <= 63",message="name must be at most 63 characters"

// MapPort is the Schema for the mapports API.
type MapPort struct {
	metav1.TypeMeta `json:",inline"`
	// +optional
	metav1.ObjectMeta `json:"metadata,omitempty"`

	// +required
	Spec MapPortSpec `json:"spec,omitempty"`
	// +optional
	Status MapPortStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// MapPortList contains a list of MapPort.
type MapPortList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MapPort `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &MapPort{}, &MapPortList{})
		return nil
	})
}
