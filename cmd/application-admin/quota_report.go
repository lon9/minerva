package main

import (
	"context"

	"sigs.k8s.io/controller-runtime/pkg/client"

	paasv1beta1 "github.com/lon9/minerva/apis/paas/v1beta1"
	"github.com/lon9/minerva/pkg/quotareport"
)

// quotaReporters reports the real count of every quota kind application-admin reserves, so Project
// Service can correct reservations leaked by a failed return (IMP-21). Volumes being deleted count,
// as they do against the per-Project limit: they still hold their disks.
func quotaReporters(kube client.Reader, clusterIDs func() []string, platform quotareport.Client) []*quotareport.Reporter {
	reporter := func(kind string, newList func() client.ObjectList) *quotareport.Reporter {
		return &quotareport.Reporter{
			Kind: kind, ClusterIDs: clusterIDs, Client: platform,
			Count: func(ctx context.Context) (map[string]int, error) {
				return quotareport.CountByProject(ctx, kube, newList())
			},
		}
	}
	return []*quotareport.Reporter{
		reporter("application", func() client.ObjectList { return &paasv1beta1.ApplicationList{} }),
		reporter("volume", func() client.ObjectList { return &paasv1beta1.VolumeList{} }),
	}
}
