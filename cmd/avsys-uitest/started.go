package main

import (
	"net/http"

	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/internal/api"
	"github.com/GT-Drehmal/avSYS/internal/controller"
)

// Nothing runs here, so nothing starts a server's game. A test that needs
// one running, as the cluster would have it, asks for that by POST
// /uitest/started?org=&server=: the server is set to run, said to be
// running, and has a pod with its game in it, noted as started with the
// settings it has now, as the controller makes one.
func startedServer(srv *api.Server, cluster client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, name := r.URL.Query().Get("org"), r.URL.Query().Get("server")
		if !seedName.MatchString(org) || !seedName.MatchString(name) {
			http.Error(w, "org and server", http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		mc := &avsysv1.MinecraftServer{}
		if err := cluster.Get(ctx, client.ObjectKey{Namespace: srv.Namespace(org), Name: name}, mc); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		mc.Spec.State = avsysv1.StateRunning
		if err := cluster.Update(ctx, mc); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mc.Status.Phase, mc.Status.ObservedGeneration = avsysv1.PhaseRunning, mc.Generation
		if err := cluster.Status().Update(ctx, mc); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: mc.Namespace, Name: mc.Name},
			Spec: corev1.PodSpec{Containers: []corev1.Container{{Name: controller.MinecraftContainer}, {Name: controller.WorkspaceContainer}}}}
		controller.NoteStartedWith(pod, &mc.Spec)
		_ = cluster.Delete(ctx, pod)
		if err := cluster.Create(ctx, pod); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// archivedServer stands in for the controller putting away a server the
// panel marked archived, which here nothing would: POST
// /uitest/archived?org=&server=&how=kept|freed marks it and says so, as an
// archive that finished leaves it.
func archivedServer(srv *api.Server, cluster client.Client) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		org, name, how := r.URL.Query().Get("org"), r.URL.Query().Get("server"), r.URL.Query().Get("how")
		if !seedName.MatchString(org) || !seedName.MatchString(name) || (how != controller.ArchivedKept && how != controller.ArchivedFreed) {
			http.Error(w, "org, server and how", http.StatusBadRequest)
			return
		}
		ctx := r.Context()
		mc := &avsysv1.MinecraftServer{}
		if err := cluster.Get(ctx, client.ObjectKey{Namespace: srv.Namespace(org), Name: name}, mc); err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		mc.Spec.State = avsysv1.StateStopped
		if mc.Annotations == nil {
			mc.Annotations = map[string]string{}
		}
		delete(mc.Annotations, avsysv1.AnnotationAsleep)
		mc.Annotations[avsysv1.AnnotationArchived] = how
		if err := cluster.Update(ctx, mc); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		mc.Status.Phase, mc.Status.Message, mc.Status.Players = avsysv1.PhaseStopped, "Archived.", nil
		if err := cluster.Status().Update(ctx, mc); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		_ = cluster.Delete(ctx, &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: mc.Namespace, Name: mc.Name}})
		w.WriteHeader(http.StatusNoContent)
	}
}
