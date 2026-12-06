package api

// The storage class new servers' volumes are asked for with, where the
// server does not name one: set for the whole panel by its administrator,
// from the classes the cluster has. Where a volume then lives, on which
// disk or pool of disks, is that class's to say (see docs/install.md).
// Left unset, a volume is asked for with no class, and the cluster's
// default class provides it, as before there was this setting. It is
// written into each new server when it is made, so changing it moves no
// server, and an existing server keeps the volume it has.

import (
	"context"
	"net/http"
	"slices"
	"strings"

	storagev1 "k8s.io/api/storage/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// storageClassKey is the setting naming the storage class of new servers'
// volumes; none or "" for the cluster's default.
const storageClassKey = "servers.storage-class"

// defaultClassAnnotations mark the cluster's default class, the beta one
// as older clusters have it.
var defaultClassAnnotations = []string{"storageclass.kubernetes.io/is-default-class", "storageclass.beta.kubernetes.io/is-default-class"}

var errCannotListClasses = &Error{Status: http.StatusConflict, Code: "cannot_list", Message: "avSYS may not read the cluster's storage classes."}

// storageClassView is one of the cluster's storage classes.
type storageClassView struct {
	Name        string `json:"name"`
	Provisioner string `json:"provisioner"`
	// Default is whether it is the cluster's default class.
	Default bool `json:"default,omitempty"`
}

// defaultStorageClass is the class new servers' volumes are asked for
// with, or "" for the cluster's default.
func (s *Server) defaultStorageClass(ctx context.Context) string {
	v, err := s.Store.Setting(ctx, storageClassKey)
	if err != nil {
		return ""
	}
	return v
}

// withDefaultStorage gives a server about to be made the panel's class
// for its volume, unless it names one of its own.
func (s *Server) withDefaultStorage(ctx context.Context, spec *avsysv1.MinecraftServerSpec) {
	if spec.Storage.StorageClassName != nil {
		return
	}
	if class := s.defaultStorageClass(ctx); class != "" {
		spec.Storage.StorageClassName = &class
	}
}

// storageClasses are the cluster's storage classes, by name.
func (s *Server) storageClasses(ctx context.Context) ([]storageClassView, error) {
	var list storagev1.StorageClassList
	if err := s.nodeReader().List(ctx, &list); apierrors.IsForbidden(err) {
		return nil, errCannotListClasses
	} else if err != nil {
		return nil, err
	}
	out := make([]storageClassView, 0, len(list.Items))
	for _, c := range list.Items {
		v := storageClassView{Name: c.Name, Provisioner: c.Provisioner}
		for _, a := range defaultClassAnnotations {
			if c.Annotations[a] == "true" {
				v.Default = true
			}
		}
		out = append(out, v)
	}
	slices.SortFunc(out, func(a, b storageClassView) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// listStorageClasses is the cluster's storage classes, for choosing the
// one new servers are made on. **Instance admin.**
func (s *Server) listStorageClasses(w http.ResponseWriter, r *http.Request, u *store.User) error {
	if !u.IsAdmin {
		return errForbidden
	}
	classes, err := s.storageClasses(r.Context())
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, map[string]any{"classes": classes, "storageClass": s.defaultStorageClass(r.Context())})
	return nil
}

// setStorageClass sets the class new servers' volumes are asked for with:
// one the cluster has, or "" for the cluster's default.
func (s *Server) setStorageClass(ctx context.Context, u *store.User, class string) error {
	class = strings.TrimSpace(class)
	if class != "" {
		if !nodeName.MatchString(class) {
			return errBadRequest("%q is not a storage class's name.", class)
		}
		err := s.nodeReader().Get(ctx, client.ObjectKey{Name: class}, &storagev1.StorageClass{})
		if apierrors.IsNotFound(err) {
			return errBadRequest("The cluster has no storage class named %s.", class)
		} else if apierrors.IsForbidden(err) {
			return errCannotListClasses
		} else if err != nil {
			return err
		}
	}
	if err := s.Store.SetSetting(ctx, storageClassKey, class); err != nil {
		return err
	}
	s.audit(ctx, u, nil, "panel.storage-class", class, "")
	return nil
}
