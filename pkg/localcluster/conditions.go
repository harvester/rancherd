package localcluster

import (
	"context"
	"fmt"
	"time"

	"github.com/sirupsen/logrus"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/retry"

	"github.com/harvester/rancherd/pkg/kubectl"
)

const (
	clusterName           = "local"
	fleetClusterNamespace = "fleet-local"

	conditionReady = "Ready"

	pollInterval = 2 * time.Second
	// A request that gets no response fails after this period, so that the
	// poll loop can retry it.
	requestTimeout = 30 * time.Second
)

var (
	managementClusterGVR = schema.GroupVersionResource{
		Group:    "management.cattle.io",
		Version:  "v3",
		Resource: "clusters",
	}
	fleetClusterGVR = schema.GroupVersionResource{
		Group:    "fleet.cattle.io",
		Version:  "v1alpha1",
		Resource: "clusters",
	}

	// managedConditions are only reported by the multi-cluster-management
	// controllers of Rancher, which do not run in an embedded Rancher.
	managedConditions = []string{"ProbeSucceeded", "ControllersRunning", "PreBootstrapped"}
)

// SetConditions marks the conditions of the management cluster "local" that
// nothing reports in an embedded Rancher as True, and waits until the Fleet
// cluster of the local cluster is created.
//
// Since Rancher v2.16.0, the Ready condition of a management cluster is a
// summary of these conditions. Without them the local cluster never becomes
// ready, so its Fleet cluster is not created and no bundle is deployed. The
// same conditions also gate the provider detection and the pre-bootstrap
// flow of the planner.
func SetConditions(ctx context.Context, kubeconfig string) error {
	kubeconfig, err := kubectl.GetKubeconfig(kubeconfig)
	if err != nil {
		return err
	}

	conf, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return err
	}
	conf.Timeout = requestTimeout

	client, err := dynamic.NewForConfig(conf)
	if err != nil {
		return err
	}

	return wait.PollUntilContextCancel(ctx, pollInterval, true, func(ctx context.Context) (bool, error) {
		done, err := setConditions(ctx, client)
		if err != nil {
			logrus.Infof("Waiting for the local cluster: %v", err)
			return false, nil
		}
		return done, nil
	})
}

// setConditions returns true once the conditions are set and the Fleet cluster
// exists. The Ready condition is only forced before the Fleet cluster is
// created. After that, Rancher is left alone to report it.
//
// The check of the Fleet cluster and the update are separate requests, so one
// more forced Ready may be written right after the Fleet cluster is created.
// That is harmless: Rancher sets Ready again the next time it reconciles the
// provisioning cluster, like after every forced Ready before.
func setConditions(ctx context.Context, client dynamic.Interface) (bool, error) {
	fleetClusterExists := true
	if _, err := client.Resource(fleetClusterGVR).Namespace(fleetClusterNamespace).Get(ctx, clusterName, metav1.GetOptions{}); err != nil {
		// A missing Fleet CRD is reported as not found as well. Any other
		// error says nothing about the Fleet cluster, so Ready is not forced.
		if !apierrors.IsNotFound(err) {
			return false, fmt.Errorf("failed to get Fleet cluster %s/%s: %w", fleetClusterNamespace, clusterName, err)
		}
		logrus.Infof("Fleet cluster %s/%s is not created yet: %v", fleetClusterNamespace, clusterName, err)
		fleetClusterExists = false
	}

	conditionTypes := managedConditions
	if !fleetClusterExists {
		conditionTypes = append([]string{conditionReady}, managedConditions...)
	}

	clusters := client.Resource(managementClusterGVR)
	err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
		cluster, err := clusters.Get(ctx, clusterName, metav1.GetOptions{})
		if err != nil {
			return err
		}

		changed, err := markConditionsTrue(cluster, conditionTypes, time.Now())
		if err != nil || !changed {
			return err
		}

		logrus.Infof("Setting conditions %v of management cluster %s to True", conditionTypes, clusterName)
		_, err = clusters.UpdateStatus(ctx, cluster, metav1.UpdateOptions{})
		return err
	})
	if err != nil {
		return false, fmt.Errorf("failed to set conditions of management cluster %s: %w", clusterName, err)
	}

	return fleetClusterExists, nil
}

// markConditionsTrue sets the given conditions to True in the status of the
// cluster and keeps the other conditions untouched. It returns false if the
// cluster already has all of them.
func markConditionsTrue(cluster *unstructured.Unstructured, conditionTypes []string, now time.Time) (bool, error) {
	conditions, _, err := unstructured.NestedSlice(cluster.Object, "status", "conditions")
	if err != nil {
		return false, err
	}

	changed := false
	for _, conditionType := range conditionTypes {
		desired := map[string]interface{}{
			"type":           conditionType,
			"status":         string(metav1.ConditionTrue),
			"lastUpdateTime": now.UTC().Format(time.RFC3339),
		}

		found := false
		for i := range conditions {
			condition, ok := conditions[i].(map[string]interface{})
			if !ok || condition["type"] != conditionType {
				continue
			}
			found = true
			if condition["status"] != string(metav1.ConditionTrue) {
				conditions[i] = desired
				changed = true
			}
			break
		}

		if !found {
			conditions = append(conditions, desired)
			changed = true
		}
	}

	if !changed {
		return false, nil
	}
	return true, unstructured.SetNestedSlice(cluster.Object, conditions, "status", "conditions")
}
