package manifest

import (
	"context"
	"fmt"

	"google.golang.org/protobuf/proto"

	applicationv1 "github.com/lon9/minerva/proto/paas/application/v1"
	configv1 "github.com/lon9/minerva/proto/paas/config/v1"
)

// A Config's kvRefs and databaseRefs hold ids on the wire, which exist only
// after the store is created. In a manifest the same fields (kvStoreId, databaseId)
// hold the store's name, so one file works in every Environment; apply resolves
// the names to ids, and export writes them back. An Application's and a Job's
// volumes[].volumeId work the same way, holding the Volume's name.

// specTarget is a KVStore, Database or Volume a spec refers to, by name.
type specTarget struct {
	kind Kind
	name string
}

// specTargets lists the stores and Volumes a spec refers to; empty for a spec
// that refers to none.
func specTargets(spec proto.Message) []specTarget {
	var out []specTarget
	for _, m := range volumeMounts(spec) {
		out = append(out, specTarget{KindVolume, m.GetVolumeId()})
	}
	cfg, ok := spec.(*configv1.CreateConfigRevisionRequest)
	if !ok {
		return out
	}
	for _, r := range cfg.GetKvRefs() {
		out = append(out, specTarget{KindKV, r.GetKvStoreId()})
	}
	for _, r := range cfg.GetDatabaseRefs() {
		out = append(out, specTarget{KindDatabase, r.GetDatabaseId()})
	}
	return out
}

// volumeMounts returns the mounts held by an Application or Job spec (or by the
// live Application or Job), nil for anything else. The mounts are the message's
// own, so changing one changes the message.
func volumeMounts(spec proto.Message) []*applicationv1.VolumeMount {
	switch m := spec.(type) {
	case *applicationv1.CreateApplicationRequest:
		return m.GetVolumes()
	case *applicationv1.Application:
		return m.GetVolumes()
	case *applicationv1.CreateJobRequest:
		return m.GetSettings().GetVolumes()
	case *applicationv1.Job:
		return m.GetSettings().GetVolumes()
	}
	return nil
}

// withTargetIDs returns res with the names in its Config's kvRefs and
// databaseRefs, and in an Application's or Job's volumes, replaced by ids. A
// target that the manifest declares but that does not exist yet keeps its name:
// the resource is then planned as a change, and its ids are filled in when apply
// reaches it. planned may be nil.
func withTargetIDs(ctx context.Context, f Finder, res Resolved, planned map[string]Entry) (Resolved, error) {
	if len(specTargets(res.Spec)) == 0 {
		return res, nil
	}
	spec := proto.Clone(res.Spec)
	for _, m := range volumeMounts(spec) {
		id, pending, err := targetID(ctx, f, res, KindVolume, m.VolumeId, planned)
		if err != nil {
			return Resolved{}, fmt.Errorf("volumes %s: %w (give the Volume's name, not its id)", m.MountPath, err)
		}
		if !pending {
			m.VolumeId = id
		}
	}
	res.Spec = spec
	cfg, ok := spec.(*configv1.CreateConfigRevisionRequest)
	if !ok {
		return res, nil
	}
	for _, r := range cfg.KvRefs {
		id, pending, err := targetID(ctx, f, res, KindKV, r.KvStoreId, planned)
		if err != nil {
			return Resolved{}, fmt.Errorf("kvRefs %s: %w (give the KVStore's name, not its id)", r.Name, err)
		}
		if !pending {
			r.KvStoreId = id
		}
	}
	for _, r := range cfg.DatabaseRefs {
		id, pending, err := targetID(ctx, f, res, KindDatabase, r.DatabaseId, planned)
		if err != nil {
			return Resolved{}, fmt.Errorf("databaseRefs %s: %w (give the Database's name, not its id)", r.Name, err)
		}
		if !pending {
			r.DatabaseId = id
		}
	}
	return res, nil
}

// storeNames maps the ids of an Environment's KVStores, Databases and Volumes to names.
type storeNames struct{ kv, database, volume map[string]string }

// mounted returns live, an Application or Job, with the ids of its volumes
// replaced by names, and the ids it could not name.
func (n storeNames) mounted(live proto.Message) (proto.Message, []string) {
	out := proto.Clone(live)
	var unknown []string
	for _, m := range volumeMounts(out) {
		if name, ok := n.volume[m.VolumeId]; ok {
			m.VolumeId = name
		} else {
			unknown = append(unknown, m.VolumeId)
		}
	}
	return out, unknown
}

// named returns rev with the ids in its kvRefs and databaseRefs replaced by
// names, and the ids it could not name.
func (n storeNames) named(rev *configv1.ConfigRevision) (*configv1.ConfigRevision, []string) {
	out := proto.Clone(rev).(*configv1.ConfigRevision)
	var unknown []string
	for _, r := range out.KvRefs {
		if name, ok := n.kv[r.KvStoreId]; ok {
			r.KvStoreId = name
		} else {
			unknown = append(unknown, r.KvStoreId)
		}
	}
	for _, r := range out.DatabaseRefs {
		if name, ok := n.database[r.DatabaseId]; ok {
			r.DatabaseId = name
		} else {
			unknown = append(unknown, r.DatabaseId)
		}
	}
	return out, unknown
}
