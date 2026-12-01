package localcluster

import (
	"context"
	"testing"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	k8stesting "k8s.io/client-go/testing"
)

func newCluster(conditions ...interface{}) *unstructured.Unstructured {
	cluster := &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "management.cattle.io/v3",
		"kind":       "Cluster",
		"metadata":   map[string]interface{}{"name": clusterName},
	}}
	if conditions != nil {
		_ = unstructured.SetNestedSlice(cluster.Object, conditions, "status", "conditions")
	}
	return cluster
}

func newFleetCluster() *unstructured.Unstructured {
	return &unstructured.Unstructured{Object: map[string]interface{}{
		"apiVersion": "fleet.cattle.io/v1alpha1",
		"kind":       "Cluster",
		"metadata":   map[string]interface{}{"name": clusterName, "namespace": fleetClusterNamespace},
	}}
}

func condition(conditionType, status string) map[string]interface{} {
	return map[string]interface{}{"type": conditionType, "status": status}
}

func statuses(t *testing.T, cluster *unstructured.Unstructured) map[string]string {
	t.Helper()
	conditions, _, err := unstructured.NestedSlice(cluster.Object, "status", "conditions")
	if err != nil {
		t.Fatal(err)
	}
	result := map[string]string{}
	for _, c := range conditions {
		m := c.(map[string]interface{})
		conditionType := m["type"].(string)
		if _, ok := result[conditionType]; ok {
			t.Fatalf("condition %s is duplicated", conditionType)
		}
		result[conditionType] = m["status"].(string)
	}
	return result
}

func TestMarkConditionsTrue(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	all := append([]string{conditionReady}, managedConditions...)

	tests := []struct {
		name        string
		cluster     *unstructured.Unstructured
		types       []string
		wantChanged bool
		want        map[string]string
	}{
		{
			name:        "no status",
			cluster:     newCluster(),
			types:       managedConditions,
			wantChanged: true,
			want: map[string]string{
				"ProbeSucceeded": "True", "ControllersRunning": "True", "PreBootstrapped": "True",
			},
		},
		{
			name: "unknown conditions are replaced and others are kept",
			cluster: newCluster(
				map[string]interface{}{"type": "Ready", "status": "Unknown", "reason": "ClusterProgressing", "message": "waiting"},
				condition("Connected", "True"),
				condition("ProbeSucceeded", "Unknown"),
				condition("ControllersRunning", "Unknown"),
				condition("DefaultProjectCreated", "Unknown"),
			),
			types:       all,
			wantChanged: true,
			want: map[string]string{
				"Ready": "True", "Connected": "True", "ProbeSucceeded": "True", "ControllersRunning": "True",
				"PreBootstrapped": "True", "DefaultProjectCreated": "Unknown",
			},
		},
		{
			name: "ready is left alone when it is not requested",
			cluster: newCluster(
				condition("Ready", "Unknown"),
				condition("ProbeSucceeded", "True"),
				condition("ControllersRunning", "True"),
				condition("PreBootstrapped", "True"),
			),
			types:       managedConditions,
			wantChanged: false,
			want: map[string]string{
				"Ready": "Unknown", "ProbeSucceeded": "True", "ControllersRunning": "True", "PreBootstrapped": "True",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			changed, err := markConditionsTrue(tt.cluster, tt.types, now)
			if err != nil {
				t.Fatal(err)
			}
			if changed != tt.wantChanged {
				t.Errorf("changed = %v, want %v", changed, tt.wantChanged)
			}
			got := statuses(t, tt.cluster)
			if len(got) != len(tt.want) {
				t.Errorf("conditions = %v, want %v", got, tt.want)
			}
			for conditionType, status := range tt.want {
				if got[conditionType] != status {
					t.Errorf("condition %s = %q, want %q", conditionType, got[conditionType], status)
				}
			}
		})
	}
}

func TestMarkConditionsTrueDropsStaleReason(t *testing.T) {
	cluster := newCluster(map[string]interface{}{
		"type": "Ready", "status": "Unknown", "reason": "ClusterProgressing", "message": "waiting",
	})
	if _, err := markConditionsTrue(cluster, []string{conditionReady}, time.Now()); err != nil {
		t.Fatal(err)
	}
	conditions, _, _ := unstructured.NestedSlice(cluster.Object, "status", "conditions")
	ready := conditions[0].(map[string]interface{})
	if _, ok := ready["reason"]; ok {
		t.Errorf("reason is kept: %v", ready)
	}
	if _, ok := ready["message"]; ok {
		t.Errorf("message is kept: %v", ready)
	}
}

func newFakeClient(objects ...runtime.Object) *dynamicfake.FakeDynamicClient {
	return dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
		managementClusterGVR: "ClusterList",
		fleetClusterGVR:      "ClusterList",
	}, objects...)
}

func TestSetConditions(t *testing.T) {
	ctx := context.Background()

	t.Run("forces ready until the fleet cluster exists", func(t *testing.T) {
		client := newFakeClient(newCluster(condition("Ready", "Unknown"), condition("ProbeSucceeded", "Unknown")))

		done, err := setConditions(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		if done {
			t.Error("done = true without a fleet cluster")
		}

		cluster, err := client.Resource(managementClusterGVR).Get(ctx, clusterName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		got := statuses(t, cluster)
		for _, conditionType := range append([]string{conditionReady}, managedConditions...) {
			if got[conditionType] != "True" {
				t.Errorf("condition %s = %q, want True", conditionType, got[conditionType])
			}
		}
	})

	t.Run("keeps ready once the fleet cluster exists", func(t *testing.T) {
		client := newFakeClient(newCluster(condition("Ready", "Unknown")), newFleetCluster())

		done, err := setConditions(ctx, client)
		if err != nil {
			t.Fatal(err)
		}
		if !done {
			t.Error("done = false with a fleet cluster")
		}

		cluster, err := client.Resource(managementClusterGVR).Get(ctx, clusterName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		got := statuses(t, cluster)
		if got["Ready"] != "Unknown" {
			t.Errorf("condition Ready = %q, want Unknown", got["Ready"])
		}
		for _, conditionType := range managedConditions {
			if got[conditionType] != "True" {
				t.Errorf("condition %s = %q, want True", conditionType, got[conditionType])
			}
		}
	})

	t.Run("keeps ready when the fleet cluster can not be read", func(t *testing.T) {
		client := newFakeClient(newCluster(condition("Ready", "False")), newFleetCluster())
		client.PrependReactor("get", "clusters", func(action k8stesting.Action) (bool, runtime.Object, error) {
			if action.GetResource() != fleetClusterGVR {
				return false, nil, nil
			}
			return true, nil, apierrors.NewServiceUnavailable("etcd is unavailable")
		})

		done, err := setConditions(ctx, client)
		if err == nil || done {
			t.Errorf("done = %v, err = %v, want an error", done, err)
		}

		cluster, err := client.Resource(managementClusterGVR).Get(ctx, clusterName, metav1.GetOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if got := statuses(t, cluster); len(got) != 1 || got["Ready"] != "False" {
			t.Errorf("conditions = %v, want only Ready=False", got)
		}
	})

	t.Run("fails while the management cluster is missing", func(t *testing.T) {
		if _, err := setConditions(ctx, newFakeClient()); err == nil {
			t.Error("err = nil without a management cluster")
		}
	})
}
