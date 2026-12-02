package api

import (
	"encoding/json"
	"net/http"

	jsonpatch "gopkg.in/evanphx/json-patch.v4"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/store"
)

// errNothingToDiscard is the answer for a server with nothing waiting for a
// restart that can be put back.
var errNothingToDiscard = &Error{Status: http.StatusConflict, Code: "nothing_pending", Message: "No changes to discard."}

// discardPending puts back what waits for a restart of a server's game as
// the game started with it (POST /orgs/{org}/servers/{server}/discard), so
// that nothing waits any more. It is a change of settings like any other,
// by the same checks and for the same people, logged as a discard. Content
// and a picture changed are not put back: their files changed already (see
// controller.Discard).
func (s *Server) discardPending(w http.ResponseWriter, r *http.Request, u *store.User) error {
	a, mc, err := s.server(r, u, store.RoleAdmin)
	if err != nil {
		return err
	}
	return s.changeSpec(w, r, u, a, mc, func(mc *avsysv1.MinecraftServer) (json.RawMessage, error) {
		pod := &corev1.Pod{}
		if err := s.Client.Get(r.Context(), client.ObjectKeyFromObject(mc), pod); apierrors.IsNotFound(err) {
			return nil, errNothingToDiscard
		} else if err != nil {
			return nil, err
		}
		was, ok := controller.StartedWith(pod)
		if !ok || !pod.DeletionTimestamp.IsZero() || !runsGame(pod) || !controller.WantsMinecraft(mc) {
			return nil, errNothingToDiscard
		}
		back, names := controller.Discard(was, mc, controller.Config{})
		if len(names) == 0 {
			return nil, errNothingToDiscard
		}
		now, err := json.Marshal(mc.Spec)
		if err != nil {
			return nil, err
		}
		then, err := json.Marshal(back)
		if err != nil {
			return nil, err
		}
		return jsonpatch.CreateMergePatch(now, then)
	}, nil, false, "server.discard")
}

// runsGame says whether a server's pod has its game in it, running or not.
func runsGame(pod *corev1.Pod) bool {
	for _, c := range pod.Spec.Containers {
		if c.Name == controller.MinecraftContainer {
			return true
		}
	}
	return false
}
