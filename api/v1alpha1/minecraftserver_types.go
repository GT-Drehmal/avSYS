package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

const (
	// LabelOrg marks namespaces (and everything in them) that belong to an avSYS organization.
	LabelOrg = "avsys.dev/org"
	// LabelServer is set on every object owned by a MinecraftServer.
	LabelServer = "avsys.dev/server"
	// AnnotationAsleep is set on a MinecraftServer that was scaled down for being idle.
	// Removing it wakes the server.
	AnnotationAsleep = "avsys.dev/asleep"
	// AnnotationNode records the node chosen for a server when it was first
	// placed. Its volume lives there, so it keeps running there.
	AnnotationNode = "avsys.dev/node"
	// LabelNodeScore is set on nodes to their relative single-core speed.
	// New servers go to the highest-scoring node that has room.
	LabelNodeScore = "avsys.dev/score"
	// LabelNodeHosts set to "false" on a node keeps game servers off it.
	LabelNodeHosts = "avsys.dev/game-servers"
	// AnnotationSavingPaused is set while the panel has told a running game
	// to hold its saves for a snapshot. A panel that starts and finds it set
	// was interrupted before it could switch saving back on, and does so.
	AnnotationSavingPaused = "avsys.dev/saving-paused"
	// AnnotationRestoring is set, to the snapshot's ID, while a restore is
	// putting a server's files back, and removed when it has finished. One
	// that is still there with no restore running was cut short, and the
	// files may be a mix of two states: the game is not started on them.
	AnnotationRestoring = "avsys.dev/restoring"
	// AnnotationImporting is set while an archive is unpacked into a server,
	// and removed when that has finished. One still there with no import
	// running was cut short: the game is not started, and the server can be
	// imported into again.
	AnnotationImporting = "avsys.dev/importing"
	// AnnotationCreating is set next to AnnotationRestoring on a server that
	// is being made from a snapshot, and removed with it. One that still has
	// it with nothing running never received all of its files. There is
	// nothing in it worth keeping: it is deleted and made again.
	AnnotationCreating = "avsys.dev/creating"
	// AnnotationMoving is set, to a node's name, while a server is being
	// moved there: a volume of it that is tied to another node is deleted,
	// with its pod, and one is made on that node. The server's files are in
	// a snapshot taken before it is set, and are put back from there; it is
	// held stopped by AnnotationRestoring meanwhile. The panel removes it
	// once they are; a volume already on that node is left alone.
	AnnotationMoving = "avsys.dev/moving"
	// AnnotationMoveWas is set, to the state it was in, from when a move
	// stops a server until the move is over. A move cut short, by the panel
	// restarting, before AnnotationMoving was set, has not touched its
	// files: the panel then puts it back in that state.
	AnnotationMoveWas = "avsys.dev/move-was"
	// AnnotationAutoOps lists the players the panel has made operators on a
	// server for their role in its organization, separated by commas. Only
	// these are ever taken off again by it: operators made any other way
	// are not its to remove.
	AnnotationAutoOps = "avsys.dev/auto-ops"
	// AnnotationAutoWhitelist is the same for the players the panel has put
	// on a server's whitelist for being members of its organization.
	AnnotationAutoWhitelist = "avsys.dev/auto-whitelist"
	// AnnotationContentLeft lists files of content taken off a server that
	// the panel could not delete then, one path per line, for it to delete
	// when it next can.
	AnnotationContentLeft = "avsys.dev/content-left"
	// AnnotationFoundContent is what the panel last found in a server's
	// content folders that it did not put there itself: mods, plugins and
	// datapacks added by hand or brought in with its files, as JSON.
	AnnotationFoundContent = "avsys.dev/found-content"
	// AnnotationImported notes the files of content the panel took into a
	// server's list from its folders, by path under /data, to the entry
	// each is, as JSON, until the image has installed them as its own.
	AnnotationImported = "avsys.dev/imported"
	// AnnotationContentRemoved notes files taken into a server's list from
	// its folders whose entries someone took off it through the panel: each
	// is deleted while it still has the SHA-1 noted, as JSON.
	AnnotationContentRemoved = "avsys.dev/content-removed"
	// AnnotationSettled is "<pod UID>@<generation>": the pod runs what the
	// server's settings of that generation say, though it was made with
	// earlier ones, as when content it has in its files was taken into its
	// list. Such a change is not one to restart it for.
	AnnotationSettled = "avsys.dev/settled"
	// AnnotationPictureChanged is "<pod UID>/<restart count>": the game that
	// was up, in that pod, when the server's picture was last changed. The
	// game reads its picture only as it starts, so until that game stops,
	// the new one waits for a restart (see PendingPicture).
	AnnotationPictureChanged = "avsys.dev/picture-changed"
	// AnnotationPublicPorts records the public ports given out to the extra
	// ports of a server that shares the router's address, as name=port,...
	// They are the server's for as long as it has those ports.
	AnnotationPublicPorts = "avsys.dev/public-ports"
	// AnnotationArchived is set on a server put away: it is stopped and has
	// no pod, so it takes no memory, and cannot be started or woken until it
	// is taken off. "kept" keeps its volume; "freed" removed it, and the
	// server's files are only in its snapshots, the newest of which is put
	// back when it is unarchived.
	AnnotationArchived = "avsys.dev/archived"
	// AnnotationRestart is copied to the pod template; changing it rolls the pod.
	AnnotationRestart = "avsys.dev/restarted-at"
)

type DesiredState string

const (
	StateRunning DesiredState = "Running"
	StateStopped DesiredState = "Stopped"
)

type Loader string

const (
	LoaderVanilla  Loader = "vanilla"
	LoaderPaper    Loader = "paper"
	LoaderPurpur   Loader = "purpur"
	LoaderFolia    Loader = "folia"
	LoaderFabric   Loader = "fabric"
	LoaderQuilt    Loader = "quilt"
	LoaderForge    Loader = "forge"
	LoaderNeoForge Loader = "neoforge"
)

// ContentSource is where a mod, modpack or resource pack comes from.
type ContentSource string

const (
	SourceModrinth   ContentSource = "modrinth"
	SourceCurseForge ContentSource = "curseforge"
	SourceURL        ContentSource = "url"
	// SourceUpload is a file uploaded through the panel and kept on the
	// server's own volume; Project is its file name.
	SourceUpload ContentSource = "upload"
)

type ContentKind string

const (
	KindMod      ContentKind = "mod"
	KindPlugin   ContentKind = "plugin"
	KindDatapack ContentKind = "datapack"
)

// ContentRef is one installed mod, plugin or datapack.
type ContentRef struct {
	// +kubebuilder:validation:Enum=modrinth;curseforge;url;upload
	Source ContentSource `json:"source"`
	// +kubebuilder:validation:Enum=mod;plugin;datapack
	// +kubebuilder:default=mod
	Kind ContentKind `json:"kind,omitempty"`
	// Project is the Modrinth/CurseForge slug or ID, the download URL for
	// source "url", or the file name for source "upload".
	Project string `json:"project"`
	// Version pins a Modrinth version ID or CurseForge file ID. The panel
	// fills it in when an entry is added, so restarts do not change what is
	// installed. Empty (only possible for resources created outside the
	// panel) tracks the newest release compatible with the server.
	Version string `json:"version,omitempty"`
	// Java is the Java release the pinned file was compiled for, as read from
	// it by the panel. The server runs on at least this.
	Java int32 `json:"java,omitempty"`
	// File is the name a datapack from a URL is saved under, as its download
	// gave it, recorded by the panel when the entry was added. It is what
	// the panel deletes when the entry is taken off. For source "upload" it
	// is where the file is kept in the server's own files, relative to
	// /data, for one the panel found there and listed as it is: the image is
	// not handed it.
	File string `json:"file,omitempty"`
	// Title and VersionName are display metadata recorded when the entry was added.
	Title       string `json:"title,omitempty"`
	VersionName string `json:"versionName,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
	// Description is what an uploaded datapack says of itself, in its
	// pack.mcmeta, recorded when the entry was added.
	Description string `json:"description,omitempty"`
	// Provides are the mod IDs a mod's file gives the server (its own, what
	// it says it provides, and those of jars inside it), or a plugin's
	// name, read by the panel when the entry was added.
	Provides []string `json:"provides,omitempty"`
	// Dependency says the panel added the entry because other Modrinth
	// content needs it; it goes once nothing on the list does. NeededBy is
	// what on the list needs the entry, by Project, whoever added it: it is
	// not taken off while that stays.
	Dependency bool     `json:"dependency,omitempty"`
	NeededBy   []string `json:"neededBy,omitempty"`
}

// MemberPicks are members put on a list, or left off it, whatever their role.
type MemberPicks struct {
	// Also are members on the list though their role would not put them there.
	// +kubebuilder:validation:MaxItems=1000
	Also []string `json:"also,omitempty"`
	// Except are members left off it though their role would put them there.
	// +kubebuilder:validation:MaxItems=1000
	Except []string `json:"except,omitempty"`
}

// ModpackSpec installs a whole modpack. The pack decides the loader and game version.
type ModpackSpec struct {
	// Source "upload" is a Modrinth pack file (.mrpack) uploaded through the
	// panel and kept on the server's own volume.
	// +kubebuilder:validation:Enum=modrinth;curseforge;upload
	Source ContentSource `json:"source"`
	// Project is the Modrinth/CurseForge slug or ID, or for source "upload"
	// the name the file was uploaded as.
	Project string `json:"project"`
	// Version pins a Modrinth version ID or CurseForge file ID. For source
	// "upload" it is the SHA-1 of the file, which it is kept under; empty
	// until the file is uploaded.
	Version string `json:"version,omitempty"`
	// GameVersion and Loader are what the pinned pack version is built for,
	// recorded by the panel. They decide the Java the server runs on and
	// which extra mods fit.
	GameVersion string `json:"gameVersion,omitempty"`
	Loader      string `json:"loader,omitempty"`
	Title       string `json:"title,omitempty"`
	VersionName string `json:"versionName,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
}

// UploadedFile is the name an uploaded modpack is kept under in its
// server's content folder, its SHA-1, or "" for a modpack that is not an
// upload or not uploaded yet.
func (p *ModpackSpec) UploadedFile() string {
	if p == nil || p.Source != SourceUpload || !isSHA1(p.Version) {
		return ""
	}
	return p.Version + ".mrpack"
}

func isSHA1(s string) bool {
	if len(s) != 40 {
		return false
	}
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// ResourcePackSpec is the server resource pack offered to joining players.
type ResourcePackSpec struct {
	URL string `json:"url"`
	// SHA1 of the pack. The panel fills this in when it can fetch the URL.
	SHA1    string `json:"sha1,omitempty"`
	Enforce bool   `json:"enforce,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
	// Uploaded is set for a pack uploaded to the panel. It is kept in the
	// server's files, where snapshots and copies take it along, and the
	// panel serves it, at an address of its SHA1: URL is that address.
	Uploaded *UploadedPack `json:"uploaded,omitempty"`
	// Project is set for a pack picked from Modrinth or CurseForge: URL and SHA1 are of
	// the file of the version picked.
	Project *PackProject `json:"project,omitempty"`
	// Formats are the pack formats it is made for, where known: read from
	// its pack.mcmeta, or for one picked from Modrinth from the game
	// versions it is listed for. Only for saying when it does not fit the
	// server's game version.
	Formats *PackFormats `json:"formats,omitempty"`
	// Stack is set for a pack the panel joined from several, the top one
	// first, as in the game's own list of packs. Uploaded is set too: the
	// pack joined is kept and served as an uploaded one is, and so is each
	// of these, in the server's files, so that it can be joined again.
	// +kubebuilder:validation:MaxItems=32
	Stack []StackedPack `json:"stack,omitempty"`
}

// StackedPack is one of the packs a server's resource pack is joined from.
type StackedPack struct {
	// SHA1 is of its file, which is kept in the server's files by it.
	SHA1 string `json:"sha1"`
	Size int64  `json:"size"`
	// Name is the file's name as it was uploaded, or its address.
	Name string `json:"name,omitempty"`
	// Project is set for a pack picked from Modrinth.
	Project *PackProject `json:"project,omitempty"`
	Formats *PackFormats `json:"formats,omitempty"`
	// Hidden is how many of its files a pack higher up has too, and are
	// used from there, and which pack that is, by its SHA1: the one that
	// hides the most.
	Hidden   int32  `json:"hidden,omitempty"`
	HiddenBy string `json:"hiddenBy,omitempty"`
}

// PackProject is the project a resource pack was picked from, and which
// version of it.
type PackProject struct {
	// +kubebuilder:validation:Enum=modrinth;curseforge
	Source string `json:"source"`
	// ID is the project's slug or ID there.
	ID          string `json:"id"`
	Version     string `json:"version,omitempty"`
	VersionName string `json:"versionName,omitempty"`
	Title       string `json:"title,omitempty"`
	IconURL     string `json:"iconUrl,omitempty"`
}

// PackFormats are the resource pack formats a pack says it is made for,
// by their major number: a game version reads one format, and the pack
// fits the versions whose format is in this range.
type PackFormats struct {
	// +kubebuilder:validation:Minimum=1
	Min int32 `json:"min"`
	// +kubebuilder:validation:Minimum=1
	Max int32 `json:"max"`
}

// UploadedPack is what is known of a resource pack uploaded to the panel.
type UploadedPack struct {
	// Name is the file's name as it was uploaded.
	Name string      `json:"name,omitempty"`
	Size int64       `json:"size"`
	Time metav1.Time `json:"time"`
}

// WorldKind is how a server's world came to it.
type WorldKind string

const (
	// WorldNew is a world the game made, with the seed asked for if any.
	WorldNew WorldKind = "new"
	// WorldLibrary is one of the organization's library of worlds.
	WorldLibrary WorldKind = "library"
	// WorldUpload is a world uploaded as an archive of its folder.
	WorldUpload WorldKind = "upload"
	// WorldArchive is the world of a server's archive, imported with it.
	WorldArchive WorldKind = "archive"
	// WorldCopy, WorldSnapshot and WorldTemplate are a world that came with
	// a copy of a server, with a snapshot or with a template, where nothing
	// was known of where it came from before that.
	WorldCopy     WorldKind = "copy"
	WorldSnapshot WorldKind = "snapshot"
	WorldTemplate WorldKind = "template"
)

// WorldRef names a world of the library, or a template, by its ID, with the
// name it had when the world was put in: it still reads once that is
// renamed or deleted.
type WorldRef struct {
	ID   string `json:"id"`
	Name string `json:"name,omitempty"`
}

// WorldOrigin is where a server's world came from. The panel writes it
// whenever it puts a world in: a server made, its world replaced, a copy, a
// restore. It is for showing, and decides nothing about how the server runs.
type WorldOrigin struct {
	// +kubebuilder:validation:Enum=new;library;upload;archive;copy;snapshot;template
	Kind WorldKind `json:"kind"`
	// Library is the library's world, for kind library.
	Library *WorldRef `json:"library,omitempty"`
	// Seed is what a new world was made with; empty for a random one.
	Seed string `json:"seed,omitempty"`
	// Level is the world's folder, for a server that keeps several: the
	// one it was put in as the server's main world. Empty for the main
	// world as the server's settings name it.
	Level string `json:"level,omitempty"`
	// File is the archive's name, for kinds upload and archive.
	File string `json:"file,omitempty"`
	// Server, Snapshot and Template say what the world came by way of: the
	// server it was copied from, or whose snapshot it came out of, and that
	// snapshot, or the template. Of kinds copy, snapshot and template they
	// are all that is known; of another kind, the world was that before.
	Server   string    `json:"server,omitempty"`
	Snapshot string    `json:"snapshot,omitempty"`
	Template *WorldRef `json:"template,omitempty"`
	// Time is when it was put in this server.
	Time metav1.Time `json:"time,omitempty"`
}

type ExposeType string

const (
	// ExposeRouter shares the avSYS router's address; players are routed by hostname.
	ExposeRouter ExposeType = "Router"
	// ExposeLoadBalancer gives the server its own LoadBalancer Service.
	ExposeLoadBalancer ExposeType = "LoadBalancer"
	ExposeNodePort     ExposeType = "NodePort"
	// ExposeNone keeps the server reachable only inside the cluster.
	ExposeNone ExposeType = "None"
)

type ExposeSpec struct {
	// +kubebuilder:validation:Enum=Router;LoadBalancer;NodePort;None
	// +kubebuilder:default=Router
	Type ExposeType `json:"type,omitempty"`
	// Hostname players connect to, e.g. play.example.org. Required for Router.
	Hostname string `json:"hostname,omitempty"`
	// LoadBalancerIP requests a specific address (MetalLB, kube-vip, ...).
	LoadBalancerIP string `json:"loadBalancerIP,omitempty"`
	// NodePort requests a specific port for type NodePort.
	NodePort int32 `json:"nodePort,omitempty"`
	// ServiceAnnotations are added to the player-facing Service.
	ServiceAnnotations map[string]string `json:"serviceAnnotations,omitempty"`
}

// SleepSpec scales the server to zero while nobody is online. Waking on connect
// needs the router, so it only applies to expose type Router.
type SleepSpec struct {
	Enabled bool `json:"enabled,omitempty"`
	// +kubebuilder:default=15
	// +kubebuilder:validation:Minimum=1
	IdleMinutes int32 `json:"idleMinutes,omitempty"`
}

// BackupSpec says where a server departs from its organization's scheduled
// snapshots. Whatever is left out follows the organization.
type BackupSpec struct {
	// Enabled says whether the server gets scheduled snapshots at all.
	Enabled *bool `json:"enabled,omitempty"`
	// Minute of the day, in UTC, at which its snapshot is taken.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=1439
	Minute *int32 `json:"minute,omitempty"`
	// Keep is how many of its scheduled snapshots are kept.
	Keep *BackupKeep `json:"keep,omitempty"`
}

// BackupKeep is how many scheduled snapshots to keep: the newest of each of
// the last so many days, weeks, months and years. The limits are those of an
// organization's schedule.
type BackupKeep struct {
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=90
	Daily int32 `json:"daily"`
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=104
	Weekly int32 `json:"weekly"`
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=120
	Monthly int32 `json:"monthly"`
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=20
	Yearly int32 `json:"yearly"`
}

type StorageSpec struct {
	// +kubebuilder:default="10Gi"
	Size             resource.Quantity `json:"size,omitempty"`
	StorageClassName *string           `json:"storageClassName,omitempty"`
}

type ResourcesSpec struct {
	// Memory is the container memory limit. The JVM heap is sized below it,
	// leaving room for the memory Java uses outside the heap.
	// +kubebuilder:default="4Gi"
	Memory resource.Quantity `json:"memory,omitempty"`
	// CPU is an optional CPU limit.
	CPU *resource.Quantity `json:"cpu,omitempty"`
}

// JVMSpec is how the game's Java is started, beyond its memory. The panel
// checks the same when a server is changed through it; these hold for a
// server applied directly, with kubectl or GitOps, as well.
// +kubebuilder:validation:XValidation:rule="!has(self.extraFlags) || self.extraFlags.matches('^(\\\\s*-\\\\S+)*\\\\s*$')",message="extraFlags are JVM options, each starting with a dash"
// +kubebuilder:validation:XValidation:rule="!has(self.extraFlags) || !self.extraFlags.matches('(^|\\\\s)(-Xm[xs]|-XX:(Max|Initial|Min)(HeapSize|RAMPercentage)=|-XX:MaxRAM=)')",message="extraFlags cannot set the heap: that is resources.memory"
// +kubebuilder:validation:XValidation:rule="!(has(self.aikarFlags) && self.aikarFlags && has(self.extraFlags) && self.extraFlags.matches('(^|\\\\s)-XX:(\\\\+Use(ZGC|ShenandoahGC|ParallelGC|ParallelOldGC|ParNewGC|SerialGC|EpsilonGC|ConcMarkSweepGC)|-UseG1GC)(\\\\s|$)'))",message="Aikar's flags pick the G1 garbage collector; switch them off to use another"
type JVMSpec struct {
	// AikarFlags turns on Aikar's flags: G1 garbage collection tuned for the
	// game's many short-lived objects. The panel switches them on for the
	// servers it makes; left out, as for a server made before they were
	// offered or applied directly, they are off.
	AikarFlags *bool `json:"aikarFlags,omitempty"`
	// ExtraFlags are more options for the JVM. They come after the heap and
	// Aikar's flags, so one given here wins. Its memory is Resources.Memory,
	// and is not set here.
	// +kubebuilder:validation:MaxLength=2048
	ExtraFlags string `json:"extraFlags,omitempty"`
}

// ExtraPort is a port a mod or plugin listens on in the server.
// +kubebuilder:validation:XValidation:rule="self.port != 25565 && self.port != 25575",message="25565 is the game's and 25575 its console's"
// +kubebuilder:validation:XValidation:rule="self.name != 'minecraft'",message="minecraft is the game port's name"
type ExtraPort struct {
	// Name says what it is for, as voice-chat. It is the port's name in a
	// Service, held to the same rules: a letter first, a letter or digit
	// last, and no two dashes together.
	// +kubebuilder:validation:MaxLength=15
	// +kubebuilder:validation:Pattern=`^[a-z](-?[a-z0-9])*$`
	Name string `json:"name"`
	// Port is the one it listens on in the server.
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=65535
	Port int32 `json:"port"`
	// +kubebuilder:validation:Enum=TCP;UDP
	// +kubebuilder:default=TCP
	Protocol corev1.Protocol `json:"protocol,omitempty"`
	// For is the mod the panel opened it for, by its Modrinth slug, as
	// geyser. The mod is set up to listen on it, and to tell players where
	// it is reached, and it is closed again when the mod is taken off. Empty
	// is a port of the server's own, which the panel leaves alone.
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:Pattern=`^[a-z0-9_-]*$`
	For string `json:"for,omitempty"`
}

// PortStatus is where players reach an extra port.
type PortStatus struct {
	Name     string          `json:"name"`
	Port     int32           `json:"port"`
	Protocol corev1.Protocol `json:"protocol"`
	// PublicPort is the port it is reached on from outside, 0 while there
	// is none yet.
	PublicPort int32 `json:"publicPort,omitempty"`
	// Address is host:port to reach it at, when the host is known.
	Address string `json:"address,omitempty"`
	// Message says why it is not open, when it cannot be.
	Message string `json:"message,omitempty"`
}

type MinecraftServerSpec struct {
	DisplayName string `json:"displayName,omitempty"`

	// +kubebuilder:validation:Enum=Running;Stopped
	// +kubebuilder:default=Running
	State DesiredState `json:"state,omitempty"`

	// EULA must be true: https://aka.ms/MinecraftEULA
	EULA bool `json:"eula"`

	// Version is the Minecraft version, or LATEST. Ignored when a modpack is set.
	// +kubebuilder:default=LATEST
	Version string `json:"version,omitempty"`
	// +kubebuilder:validation:Enum=vanilla;paper;purpur;folia;fabric;quilt;forge;neoforge
	// +kubebuilder:default=vanilla
	Loader        Loader `json:"loader,omitempty"`
	LoaderVersion string `json:"loaderVersion,omitempty"`
	// GameJava is the Java the game version ships with, where the version's
	// name does not say: a snapshot named by the week it came out in needs
	// what the release it led to needs. The panel fills it in when the
	// version is chosen. It is 0 where the name says, and where it is not
	// known.
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=99
	GameJava int32 `json:"gameJava,omitempty"`

	Modpack *ModpackSpec `json:"modpack,omitempty"`
	Mods    []ContentRef `json:"mods,omitempty"`
	// DependenciesListed says what Modrinth entries in Mods need is listed
	// in Mods too, added by the panel as they are added, so the image is
	// told not to download dependencies itself. The panel sets it on the
	// servers it makes; one made before, or outside it, has the image
	// download them as before.
	DependenciesListed bool              `json:"dependenciesListed,omitempty"`
	ResourcePack       *ResourcePackSpec `json:"resourcePack,omitempty"`

	// Properties are server.properties entries managed by avSYS. Keys not listed
	// here are left as they are in the file, so hand edits survive.
	Properties map[string]string `json:"properties,omitempty"`
	// Ops and Whitelist are players by name, or by UUID.
	Ops       []string `json:"ops,omitempty"`
	Whitelist []string `json:"whitelist,omitempty"`
	// PlayerUUIDs is the account of each player Ops and Whitelist name, by
	// the name lowercased, so that an entry follows the player through a
	// change of name: the server is given them by UUID, and the panel keeps
	// the names current. The panel fills it in as names are added, from the
	// game's files, the accounts it knows or Mojang. A name with none, as
	// one written by hand is until then, is given to the game by name. Not
	// used where online-mode is false.
	// +kubebuilder:validation:MaxProperties=4000
	PlayerUUIDs map[string]string `json:"playerUUIDs,omitempty"`

	Resources ResourcesSpec `json:"resources,omitempty"`
	// JVM is how its Java is started.
	JVM     JVMSpec     `json:"jvm,omitzero"`
	Storage StorageSpec `json:"storage,omitempty"`
	Expose  ExposeSpec  `json:"expose,omitempty"`
	// Ports are what mods and plugins listen on beside the game: voice
	// chat, Geyser, a web map. Each is opened to players next to the
	// game's own.
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:XValidation:rule="self.all(x, self.exists_one(y, y.port == x.port && (has(y.protocol) ? y.protocol : 'TCP') == (has(x.protocol) ? x.protocol : 'TCP')))",message="each port and protocol is listed once"
	// +listType=map
	// +listMapKey=name
	Ports []ExtraPort `json:"ports,omitempty"`
	Sleep SleepSpec   `json:"sleep,omitempty"`
	// Backups is the server's own schedule for snapshots, where it has one.
	Backups *BackupSpec `json:"backups,omitempty"`
	// AutoOp says which members of the organization are operators in game
	// without anyone adding them: those with this role or a higher one who
	// have linked a Minecraft account. Empty is "operator". "off" is nobody.
	// +kubebuilder:validation:Enum="";operator;admin;owner;off
	AutoOp string `json:"autoOp,omitempty"`
	// AutoWhitelist says which members of the organization are on the
	// server's whitelist without anyone adding them: those with this role or
	// a higher one who have linked a Minecraft account. "viewer" is every
	// member. Empty and "off" are nobody. It lets nobody in by itself: the
	// whitelist has to be switched on for it to be asked.
	// +kubebuilder:validation:Enum="";viewer;operator;admin;owner;off
	AutoWhitelist string `json:"autoWhitelist,omitempty"`
	// OpMembers and WhitelistMembers pick members one by one, besides by
	// role. They go by the member's user ID in the panel, so a pick follows
	// the person through a change of Minecraft account and goes when they
	// leave the organization.
	OpMembers        *MemberPicks `json:"opMembers,omitempty"`
	WhitelistMembers *MemberPicks `json:"whitelistMembers,omitempty"`
	// WhitelistLists and OpLists are saved lists of players of the
	// organization, by their ID in the panel, whose players are on the
	// whitelist and operators. The server follows each list as it is
	// changed; a list deleted is dropped.
	// +kubebuilder:validation:MaxItems=50
	WhitelistLists []string `json:"whitelistLists,omitempty"`
	// +kubebuilder:validation:MaxItems=50
	OpLists []string `json:"opLists,omitempty"`

	// WorldOrigin is where its world came from, written by the panel as it
	// puts one in. A server made before it was kept, or outside the panel,
	// has none. It goes with the files: into snapshots, copies and back
	// with a restore.
	WorldOrigin *WorldOrigin `json:"worldOrigin,omitempty"`

	// Image overrides the server image. By default a tag of itzg/minecraft-server
	// with the right Java for the game version is chosen.
	Image string `json:"image,omitempty"`
	// Env is passed to the server container after everything avSYS sets, for
	// itzg/minecraft-server options that have no field here.
	Env []corev1.EnvVar `json:"env,omitempty"`
	// NodeSelector constrains which nodes the server may run on.
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`
}

type Phase string

const (
	PhaseStopped  Phase = "Stopped"
	PhaseStopping Phase = "Stopping"
	PhaseStarting Phase = "Starting"
	PhaseRunning  Phase = "Running"
	PhaseSleeping Phase = "Sleeping"
	PhaseError    Phase = "Error"
)

type PlayersStatus struct {
	Online int32 `json:"online"`
	Max    int32 `json:"max"`
	// Names are the players the game says are on: at most a dozen.
	Names []string `json:"names,omitempty"`
	// Sample is the same players with their UUIDs, for their heads.
	Sample []OnlinePlayer `json:"sample,omitempty"`
}

// OnlinePlayer is a player the game says is on.
type OnlinePlayer struct {
	Name string `json:"name"`
	// ID is their UUID, as the game gave it: empty where it hides who they are.
	ID string `json:"id,omitempty"`
}

// SnapshotStatus is where a server stands with its snapshots.
type SnapshotStatus struct {
	// LastTime and LastID are the newest snapshot the panel took.
	LastTime *metav1.Time `json:"lastTime,omitempty"`
	LastID   string       `json:"lastID,omitempty"`
	// LastRun is when the scheduled snapshot last ran to completion, whether
	// it took a snapshot or found nothing changed since the one before.
	LastRun *metav1.Time `json:"lastRun,omitempty"`
	// Error says why the most recent snapshot or restore failed. It is
	// cleared by the next one that succeeds.
	Error string `json:"error,omitempty"`
}

type MinecraftServerStatus struct {
	Phase   Phase  `json:"phase,omitempty"`
	Message string `json:"message,omitempty"`
	// Address is what players type into the multiplayer screen.
	Address string `json:"address,omitempty"`
	// Ports are where the server's extra ports are reached.
	Ports []PortStatus `json:"ports,omitempty"`
	// Version is the game version the running server reports.
	Version string         `json:"version,omitempty"`
	Players *PlayersStatus `json:"players,omitempty"`
	// MaxPlayers is how many players the game last said it takes. Unlike
	// Players it is kept while the server is not running, for the server
	// list to show of one that is asleep.
	MaxPlayers int32 `json:"maxPlayers,omitempty"`
	// Node is the cluster node the server runs on.
	Node string `json:"node,omitempty"`
	// LastActive is the last time a player was seen online, or the server became ready.
	LastActive *metav1.Time `json:"lastActive,omitempty"`
	Restarts   int32        `json:"restarts,omitempty"`
	// PendingRestart is true when the running server was started from an older
	// spec; the changes apply on the next restart. A change in how the panel
	// makes servers, as when it is upgraded, is none: see Outdated.
	PendingRestart bool `json:"pendingRestart,omitempty"`
	// Outdated is true when the running server's pod is not the one the
	// panel would make now: made by an earlier version of the panel, or
	// with earlier settings. Its next restart makes the pod again, rather
	// than starting the game again in the same pod.
	Outdated bool `json:"outdated,omitempty"`
	// Discardable names the settings that wait for a restart and can be put
	// back as the running game started with them instead, as in the spec's
	// JSON (see the panel's discard).
	Discardable []string `json:"discardable,omitempty"`
	// PendingPicture is true when the server's picture changed while its
	// game was up: players see the new one once the game starts again,
	// which restarting it in place is enough for.
	PendingPicture bool `json:"pendingPicture,omitempty"`
	// Snapshots is written by the panel after each snapshot or restore.
	Snapshots          *SnapshotStatus `json:"snapshots,omitempty"`
	ObservedGeneration int64           `json:"observedGeneration,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:shortName=mcs
// +kubebuilder:printcolumn:name="Phase",type=string,JSONPath=`.status.phase`
// +kubebuilder:printcolumn:name="Version",type=string,JSONPath=`.spec.version`
// +kubebuilder:printcolumn:name="Loader",type=string,JSONPath=`.spec.loader`
// +kubebuilder:printcolumn:name="Players",type=integer,JSONPath=`.status.players.online`
// +kubebuilder:printcolumn:name="Address",type=string,JSONPath=`.status.address`
type MinecraftServer struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   MinecraftServerSpec   `json:"spec,omitempty"`
	Status MinecraftServerStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true
type MinecraftServerList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []MinecraftServer `json:"items"`
}

func init() {
	SchemeBuilder.Register(&MinecraftServer{}, &MinecraftServerList{})
}
