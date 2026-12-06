package controller

import (
	"context"
	"testing"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
)

// An archived server has no pod, holds no memory, and says it is archived.
// Its volume stays unless its space was freed; one someone made by hand is
// never deleted. Taken out of the archive, it gets its pod back, stopped.
func TestArchivedServer(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, how     string
		ownVolume     bool
		volumeRemains bool
	}{
		{"kept", ArchivedKept, true, true},
		{"freed", ArchivedFreed, true, false},
		{"freed, a volume made by hand", ArchivedFreed, false, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			mc := &avsysv1.MinecraftServer{ObjectMeta: metav1.ObjectMeta{Namespace: "mc-x", Name: "world", UID: "world-uid", Annotations: map[string]string{
				avsysv1.AnnotationArchived: c.how,
			}}, Spec: avsysv1.MinecraftServerSpec{EULA: true, State: avsysv1.StateRunning}}
			mc.Status.Phase = avsysv1.PhaseRunning
			pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Namespace: "mc-x", Name: "world"}}
			pvc := &corev1.PersistentVolumeClaim{ObjectMeta: metav1.ObjectMeta{Namespace: "mc-x", Name: DataPVCName("world")}}
			if c.ownVolume {
				yes := true
				pvc.OwnerReferences = []metav1.OwnerReference{{APIVersion: "avsys.dev/v1alpha1", Kind: "MinecraftServer", Name: "world", UID: "world-uid", Controller: &yes}}
			}
			cl := fake.NewClientBuilder().WithScheme(scheme).WithStatusSubresource(&avsysv1.MinecraftServer{}).WithObjects(mc, pod, pvc).Build()
			r := &Reconciler{Client: cl, Reader: cl, Scheme: scheme}
			if _, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(mc)}); err != nil {
				t.Fatal(err)
			}
			if err := cl.Get(ctx, client.ObjectKeyFromObject(pod), &corev1.Pod{}); !apierrors.IsNotFound(err) {
				t.Errorf("its pod is still there: %v", err)
			}
			err := cl.Get(ctx, client.ObjectKeyFromObject(pvc), &corev1.PersistentVolumeClaim{})
			if remains := err == nil; remains != c.volumeRemains {
				t.Errorf("volume there: %v, want %v (%v)", remains, c.volumeRemains, err)
			}
			now := &avsysv1.MinecraftServer{}
			if err := cl.Get(ctx, client.ObjectKeyFromObject(mc), now); err != nil {
				t.Fatal(err)
			}
			if now.Status.Phase != avsysv1.PhaseStopped || now.Status.Message != "Archived." {
				t.Errorf("status: %s %q, want Stopped, Archived.", now.Status.Phase, now.Status.Message)
			}
			if WantsMinecraft(now) || HoldsMemory(now) {
				t.Error("an archived server would run its game, or holds memory")
			}
		})
	}
}

// An archived server holds nothing on the node it was placed on, not even
// its workspace's share: it has no pod.
func TestArchivedServerHoldsNoRoom(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := clientgoscheme.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := avsysv1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	a := node("a", "16Gi", "")
	mc := &avsysv1.MinecraftServer{ObjectMeta: metav1.ObjectMeta{Namespace: "mc-x", Name: "old", Annotations: map[string]string{
		avsysv1.AnnotationNode: "a", avsysv1.AnnotationArchived: ArchivedKept,
	}}, Spec: avsysv1.MinecraftServerSpec{EULA: true, State: avsysv1.StateStopped}}
	cl := fake.NewClientBuilder().WithScheme(scheme).WithObjects(&a, mc).Build()
	_, reserved, err := NodeUsage(context.Background(), cl)
	if err != nil {
		t.Fatal(err)
	}
	if reserved["a"] != 0 {
		t.Errorf("an archived server holds %d bytes on its node", reserved["a"])
	}
}
