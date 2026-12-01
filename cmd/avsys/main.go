// Command avsys runs the panel: the Kubernetes controller for MinecraftServer
// resources, the HTTP API and web UI, the SSH gateway and the player router.
package main

import (
	"context"
	"crypto/rand"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/go-logr/logr"
	"golang.org/x/crypto/ssh"
	corev1 "k8s.io/api/core/v1"
	discoveryv1 "k8s.io/api/discovery/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/kubernetes"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/yaml"

	avsysv1 "github.com/GT-Drehmal/avSYS/api/v1alpha1"
	"github.com/GT-Drehmal/avSYS/deploy/crds"
	"github.com/GT-Drehmal/avSYS/internal/api"
	"github.com/GT-Drehmal/avSYS/internal/auth"
	"github.com/GT-Drehmal/avSYS/internal/backup"
	"github.com/GT-Drehmal/avSYS/internal/controller"
	"github.com/GT-Drehmal/avSYS/internal/kube"
	"github.com/GT-Drehmal/avSYS/internal/release"
	"github.com/GT-Drehmal/avSYS/internal/router"
	"github.com/GT-Drehmal/avSYS/internal/sshgw"
	"github.com/GT-Drehmal/avSYS/internal/store"
	"github.com/GT-Drehmal/avSYS/web"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

type options struct {
	dataDir   string
	backupDir string
	restic    string
	// offsiteRepository and offsitePasswordFile say where snapshots are
	// copied to and what opens them there.
	offsiteRepository   string
	offsitePasswordFile string
	httpAddr            string
	sshAddr             string
	routerAddr          string
	extraPorts          string
	extraPortsNotes     string
	packAddr            string
	packURL             string
	packCache           int
	publicURL           string
	trustedProxies      string
	sshPublicHost       string
	sshPublicPort       int
	routerPort          int
	routerDomain        string
	namespacePrefix     string
	workspaceImage      string
	workspacePull       string
	webDir              string
	podDial             string
	podIP               string
	allowSignups        bool
	installCRDs         bool
	updateCheck         bool
	// An install's own OpenID Connect provider. Its client secret is read
	// from oidcSecretFile or AVSYS_OIDC_CLIENT_SECRET, never from a flag.
	oidcIssuer        string
	oidcClientID      string
	oidcSecretFile    string
	oidcName          string
	oidcScopes        string
	oidcAllowedGroups string
	oidcGroupsClaim   string
	// twoFactor is who has to use two-factor on a panel just installed: one
	// of store.TwoFactorLevels, used until its first account is made.
	twoFactor string
	// passwords, when false, has everyone sign in through a provider.
	passwords bool
}

// env returns the value of AVSYS_<NAME> for a flag called name, or fallback.
func env(name, fallback string) string {
	if v, ok := os.LookupEnv("AVSYS_" + strings.ToUpper(strings.ReplaceAll(name, "-", "_"))); ok {
		return v
	}
	return fallback
}

func envInt(name string, fallback int) int {
	if n, err := strconv.Atoi(env(name, "")); err == nil {
		return n
	}
	return fallback
}

func parseFlags() options {
	var o options
	str := func(p *string, name, fallback, usage string) {
		flag.StringVar(p, name, env(name, fallback), usage)
	}
	str(&o.dataDir, "data-dir", "./data", "directory for the panel's database")
	str(&o.backupDir, "backup-dir", "", "directory for the organizations' snapshot repositories (default: backups under data-dir)")
	str(&o.restic, "restic", "restic", "restic binary the panel runs to keep those repositories")
	str(&o.offsiteRepository, "offsite-repository", "", "restic repository location every organization's snapshots are copied to, e.g. s3:https://s3.example.com/bucket/avsys; each organization gets its own under it")
	str(&o.offsitePasswordFile, "offsite-password-file", "", "file holding the password of the offsite repositories (or set AVSYS_OFFSITE_PASSWORD)")
	str(&o.httpAddr, "http-addr", ":8080", "address the web UI and API listen on")
	str(&o.sshAddr, "ssh-addr", ":2222", "address the SSH gateway listens on (empty disables it)")
	str(&o.routerAddr, "router-addr", ":25565", "address the Minecraft router listens on (empty disables it)")
	str(&o.publicURL, "public-url", "http://localhost:8080", "URL people open the panel at")
	str(&o.trustedProxies, "trusted-proxies", "", "addresses and ranges, separated by commas, as 127.0.0.1,100.64.0.0/10, of the reverse proxies in front of the panel: a request from one is taken to come from the address its X-Forwarded-For gives (empty: every request comes from its connection's address, and no header is read)")
	str(&o.packAddr, "pack-addr", "", "address of a listener that serves nothing but uploaded resource packs, to open to players where the panel is not (empty: the panel serves them at its own address)")
	flag.IntVar(&o.packCache, "pack-cache", envInt("pack-cache", 512), "most MiB the uploaded resource packs kept in the data directory may take (0: no limit); over it the least recently served are let go of and read from their servers' files again when asked for")
	str(&o.packURL, "pack-url", "", "URL players' games fetch uploaded resource packs from, at /packs/<sha1>.zip under it (default: public-url)")
	str(&o.sshPublicHost, "ssh-public-host", "", "hostname shown in SSH instructions (default: the host of public-url)")
	flag.IntVar(&o.sshPublicPort, "ssh-public-port", envInt("ssh-public-port", 0), "port shown in SSH instructions (default: the port of ssh-addr)")
	flag.IntVar(&o.routerPort, "router-public-port", envInt("router-public-port", 25565), "port players reach the router on")
	str(&o.extraPorts, "extra-ports", "", "range of public ports, as 25600-25699, given out to the extra ports (voice chat, Geyser, maps) of servers that share the router's address, on a LoadBalancer Service each (empty: the cluster gives each a node port)")
	str(&o.extraPortsNotes, "extra-ports-annotations", "", "annotations, as key=value,..., put on the Services of those extra ports: how the load balancer is told to share the router's address, as metallb.universe.tf/allow-shared-ip=avsys")
	str(&o.routerDomain, "router-domain", "", "domain with a wildcard DNS record pointing at the router; new servers default to <server>.<org>.<domain>")
	str(&o.namespacePrefix, "namespace-prefix", "mc-", "prefix of the namespace created for each organization")
	str(&o.workspaceImage, "workspace-image", "ghcr.io/gt-drehmal/avsys-workspace:"+version, "image for the SSH workspace next to each server")
	str(&o.workspacePull, "workspace-image-pull-policy", "", "pull policy for the workspace image (default: Kubernetes' own)")
	str(&o.webDir, "web-dir", "", "serve the web UI from this directory instead of the built-in copy")
	str(&o.podDial, "pod-dial", "auto", "how to reach pods: direct, forward (through the API server), or auto")
	str(&o.podIP, "pod-ip", "", "the panel's own address in the cluster: while a server's game is not running, the extra ports of servers that share the router's address are pointed here, to say so and to wake a sleeping one (empty: nothing answers on them then)")
	flag.BoolVar(&o.allowSignups, "allow-signups", env("allow-signups", "") == "true", "let anyone create an account without an invite")
	flag.BoolVar(&o.installCRDs, "install-crds", env("install-crds", "true") == "true", "install or upgrade the MinecraftServer CRD on startup")
	flag.BoolVar(&o.updateCheck, "update-check", env("update-check", "true") == "true", "ask GitHub every few hours whether a newer release is out, to tell the instance administrator (a build of a commit never asks)")
	str(&o.oidcIssuer, "oidc-issuer", "", "issuer URL of an OpenID Connect provider to sign in with (Authentik, Keycloak, Authelia, Google Workspace, Entra ID); the callback to register is <public-url>/api/v1/auth/oidc/callback")
	str(&o.oidcClientID, "oidc-client-id", "", "client ID registered with the OpenID Connect provider")
	str(&o.oidcSecretFile, "oidc-client-secret-file", "", "file holding the OpenID Connect client secret (or set AVSYS_OIDC_CLIENT_SECRET)")
	str(&o.oidcName, "oidc-name", "SSO", "what the sign-in button calls the OpenID Connect provider")
	str(&o.oidcScopes, "oidc-scopes", "openid profile email", "scopes asked of the OpenID Connect provider, separated by spaces")
	str(&o.oidcAllowedGroups, "oidc-allowed-groups", "", "groups, separated by commas, one of which a person must be in to sign in through the OpenID Connect provider (empty: anyone it signs in)")
	str(&o.oidcGroupsClaim, "oidc-groups-claim", "groups", "claim of the ID token (or user info) that lists a person's groups")
	flag.BoolVar(&o.passwords, "passwords", env("passwords", "true") != "false", "let people sign in with a password; false has everyone sign in through a provider, and the panel does not start if no administrator could")
	str(&o.twoFactor, "two-factor", store.TwoFactorAdmins, "who has to use two-factor on a panel just installed: nobody, admins (admins and owners of any organization), operators (and up) or everyone; the administrator too unless nobody. Used until the first account is made, then changed in Instance settings")
	flag.Parse()
	o.publicURL = strings.TrimRight(o.publicURL, "/")
	o.packURL = strings.TrimRight(o.packURL, "/")
	if o.packURL == "" {
		o.packURL = o.publicURL
	}
	return o
}

func main() {
	opts := parseFlags()
	handler := slog.NewTextHandler(os.Stderr, nil)
	log := slog.New(handler)
	ctrl.SetLogger(logr.FromSlogHandler(handler))
	if err := run(opts, log); err != nil {
		log.Error("avsys stopped", "error", err)
		os.Exit(1)
	}
}

func providers(publicURL string) (map[string]*auth.Provider, error) {
	out := map[string]*auth.Provider{}
	for _, id := range auth.ProviderIDs {
		prefix := "AVSYS_" + strings.ToUpper(id)
		clientID, secret := os.Getenv(prefix+"_CLIENT_ID"), os.Getenv(prefix+"_CLIENT_SECRET")
		if clientID == "" && secret == "" {
			continue
		}
		if clientID == "" || secret == "" {
			return nil, fmt.Errorf("%s sign-in needs both %s_CLIENT_ID and %s_CLIENT_SECRET", id, prefix, prefix)
		}
		p, err := auth.NewProvider(id, clientID, secret, publicURL)
		if err != nil {
			return nil, err
		}
		out[id] = p
	}
	return out, nil
}

// oidcProvider configures the install's OpenID Connect provider, if one is
// given.
func oidcProvider(opts options) (*auth.Provider, error) {
	secret := os.Getenv("AVSYS_OIDC_CLIENT_SECRET")
	if opts.oidcSecretFile != "" {
		data, err := os.ReadFile(opts.oidcSecretFile)
		if err != nil {
			return nil, fmt.Errorf("reading the OpenID Connect client secret: %w", err)
		}
		secret = strings.TrimSpace(string(data))
	}
	if opts.oidcIssuer == "" {
		if opts.oidcClientID != "" || secret != "" {
			return nil, errors.New("OpenID Connect sign-in needs --oidc-issuer")
		}
		return nil, nil
	}
	var groups []string
	for _, g := range strings.Split(opts.oidcAllowedGroups, ",") {
		if g = strings.TrimSpace(g); g != "" {
			groups = append(groups, g)
		}
	}
	return auth.NewOIDCProvider(auth.OIDCConfig{
		Issuer: opts.oidcIssuer, ClientID: opts.oidcClientID, ClientSecret: secret, Name: opts.oidcName,
		Scopes: strings.Fields(opts.oidcScopes), AllowedGroups: groups, GroupsClaim: opts.oidcGroupsClaim,
	}, opts.publicURL)
}

func run(opts options, log *slog.Logger) error {
	ctx := ctrl.SetupSignalHandler()

	trustedProxies, err := api.ParseTrustedProxies(opts.trustedProxies)
	if err != nil {
		return err
	}
	if !slices.Contains(store.TwoFactorLevels, opts.twoFactor) {
		return fmt.Errorf("--two-factor is %q; it is nobody, admins, operators or everyone", opts.twoFactor)
	}
	if err := os.MkdirAll(opts.dataDir, 0o700); err != nil {
		return err
	}
	st, err := store.Open(filepath.Join(opts.dataDir, "avsys.db"))
	if err != nil {
		return err
	}
	defer st.Close()
	// Who has to use two-factor, as installed, until the first account is
	// made; from then on, as set in Instance settings.
	if set, err := st.SetInstallTwoFactorLevel(ctx, opts.twoFactor); err != nil {
		return err
	} else if set {
		log.Info("no account yet: two-factor as installed", "twoFactor", opts.twoFactor)
	}

	hostKey, err := sshgw.LoadOrCreateKey(ctx, st, "host")
	if err != nil {
		return fmt.Errorf("ssh host key: %w", err)
	}
	workspaceKey, err := sshgw.LoadOrCreateKey(ctx, st, "workspace")
	if err != nil {
		return fmt.Errorf("workspace key: %w", err)
	}
	oauth, err := providers(opts.publicURL)
	if err != nil {
		return err
	}
	if p, err := oidcProvider(opts); err != nil {
		return err
	} else if p != nil {
		oauth[p.ID] = p
		// Looked up now, to say early what is wrong; one that cannot be
		// reached is looked up again when someone signs in.
		if err := p.Discover(ctx); err != nil {
			log.Warn("the OpenID Connect provider could not be reached; it is tried again at the next sign-in", "error", err)
		} else {
			log.Info("signing in through OpenID Connect is on")
		}
	}
	var setupCode string
	if !opts.passwords {
		lockedOut, err := api.CheckSignIn(ctx, st, oauth)
		for _, name := range lockedOut {
			log.Warn("passwords are off and this administrator has no linked account at a configured provider, so cannot sign in", "user", name)
		}
		if err != nil {
			return err
		}
		if count, err := st.CountUsers(ctx); err != nil {
			return err
		} else if count == 0 {
			// The first account is made through a provider by whoever opens
			// this link, which only someone who reads this log has.
			setupCode = rand.Text()
			log.Warn("no account yet: open the panel at /login?setup=" + setupCode + " and sign in to become its administrator")
		}
	}

	scheme := runtime.NewScheme()
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(avsysv1.AddToScheme(scheme))

	restCfg, err := ctrl.GetConfig()
	if err != nil {
		return fmt.Errorf("kubernetes config: %w", err)
	}
	if opts.installCRDs {
		if err := installCRDs(ctx, restCfg); err != nil {
			return fmt.Errorf("installing CRDs: %w", err)
		}
	}
	// Only objects avSYS manages are cached, and the kinds it reads rarely are
	// not cached at all, so memory does not grow with the rest of the cluster.
	managed := labels.SelectorFromSet(labels.Set{"app.kubernetes.io/managed-by": "avsys"})
	mgr, err := ctrl.NewManager(restCfg, ctrl.Options{
		Scheme:  scheme,
		Metrics: metricsserver.Options{BindAddress: "0"},
		Cache: cache.Options{ByObject: map[client.Object]cache.ByObject{
			&corev1.Pod{}:                {Label: managed},
			&corev1.Service{}:            {Label: managed},
			&discoveryv1.EndpointSlice{}: {Label: managed},
		}},
		Client: client.Options{Cache: &client.CacheOptions{
			DisableFor: []client.Object{&corev1.Secret{}, &corev1.PersistentVolumeClaim{}, &corev1.Namespace{}},
		}},
	})
	if err != nil {
		return err
	}
	clientset, err := kubernetes.NewForConfig(restCfg)
	if err != nil {
		return err
	}

	inCluster := os.Getenv("KUBERNETES_SERVICE_HOST") != ""
	switch opts.podDial {
	case "direct":
		inCluster = true
	case "forward":
		inCluster = false
	case "auto":
	default:
		return fmt.Errorf("unknown --pod-dial %q", opts.podDial)
	}
	dialer := kube.NewPodDialer(restCfg, clientset, inCluster)

	if err := mgr.GetFieldIndexer().IndexField(ctx, &avsysv1.MinecraftServer{}, router.HostnameIndex, router.IndexHostname); err != nil {
		return err
	}
	portRange, err := controller.ParsePortRange(opts.extraPorts)
	if err != nil {
		return fmt.Errorf("extra-ports: %w", err)
	}
	// The router's own port on the address they share is the game's.
	if portRange.First != 0 && int(portRange.First) <= opts.routerPort && opts.routerPort <= int(portRange.Last) {
		return fmt.Errorf("extra-ports: %s includes %d, the router's own port (--router-public-port); give a range beside it, as 25600-25699", opts.extraPorts, opts.routerPort)
	}
	// Where the panel runs in the cluster, it answers on servers' extra
	// ports while their games are not running.
	var standIn controller.StandIn
	if opts.podIP != "" {
		if net.ParseIP(opts.podIP) == nil {
			return fmt.Errorf("pod-ip: %q is not an address", opts.podIP)
		}
		standIn = &router.StandIn{Client: mgr.GetClient(), Log: log.With("component", "stand-in"), IP: opts.podIP}
	}
	// The install's CurseForge API key. One entered in the panel goes before it.
	curseForgeKey := strings.TrimSpace(os.Getenv("AVSYS_CURSEFORGE_API_KEY"))
	if err := (&controller.Reconciler{
		Client: mgr.GetClient(),
		Reader: mgr.GetAPIReader(),
		Scheme: scheme,
		Config: controller.Config{
			WorkspaceImage:           opts.workspaceImage,
			WorkspaceImagePullPolicy: corev1.PullPolicy(opts.workspacePull),
			WorkspaceAuthorizedKeys:  string(ssh.MarshalAuthorizedKey(workspaceKey.PublicKey())),
			RouterPublicPort:         opts.routerPort,
			CurseForgeKey:            func(ctx context.Context) string { return api.CurseForgeKey(ctx, st, curseForgeKey) },
			PortRange:                portRange,
			PortsServiceAnnotations:  annotationsOf(opts.extraPortsNotes),
			RouterService:            routerService(),
			PackURL:                  opts.packURL,
			StandIn:                  standIn,
		},
	}).SetupWithManager(mgr); err != nil {
		return err
	}
	if err := mgr.Add(&controller.Monitor{Client: mgr.GetClient(), Dialer: dialer, Interval: 10 * time.Second}); err != nil {
		return err
	}

	sshHost, sshPort := opts.sshPublicHost, opts.sshPublicPort
	if sshHost == "" {
		if u, err := url.Parse(opts.publicURL); err == nil {
			sshHost = u.Hostname()
		}
	}
	if sshPort == 0 {
		if _, port, err := net.SplitHostPort(opts.sshAddr); err == nil {
			sshPort, _ = strconv.Atoi(port)
		}
	}

	if opts.backupDir == "" {
		opts.backupDir = filepath.Join(opts.dataDir, "backups")
	}
	backups := &backup.Manager{Dir: opts.backupDir, Restic: opts.restic, Log: log.With("component", "backup")}
	if !backups.Available() {
		log.Warn("restic not found; snapshots are unavailable", "restic", opts.restic)
	}
	if opts.offsiteRepository != "" {
		// The password is the operator's to keep: it is what opens the copy
		// once everything the panel has is gone. It is never made up here.
		password := os.Getenv("AVSYS_OFFSITE_PASSWORD")
		if opts.offsitePasswordFile != "" {
			data, err := os.ReadFile(opts.offsitePasswordFile)
			if err != nil {
				return fmt.Errorf("reading the offsite password: %w", err)
			}
			password = strings.TrimSpace(string(data))
		}
		if password == "" {
			return errors.New("an offsite repository needs a password: set AVSYS_OFFSITE_PASSWORD or --offsite-password-file, and keep a copy of it somewhere else")
		}
		backups.Offsite = &backup.Offsite{Repository: opts.offsiteRepository, Password: password}
		log.Info("snapshots are copied offsite", "repository", opts.offsiteRepository)
	}
	gateway := &sshgw.Gateway{Store: st, Dialer: dialer, HostKey: hostKey, WorkspaceKey: workspaceKey, Log: log.With("component", "ssh")}
	server := &api.Server{
		Config: api.Config{
			PublicURL:       opts.publicURL,
			SSHHost:         sshHost,
			SSHPort:         sshPort,
			RouterDomain:    opts.routerDomain,
			NamespacePrefix: opts.namespacePrefix,
			AllowSignups:    opts.allowSignups,
			NoPasswords:     !opts.passwords,
			SetupCode:       setupCode,
			Providers:       oauth,
			Version:         version,
			PackDir:         filepath.Join(opts.dataDir, "packs"),
			CommandsDir:     filepath.Join(opts.dataDir, "commands"),
			PackURL:         opts.packURL,
			PackCache:       int64(opts.packCache) << 20,
			CurseForgeKey:   curseForgeKey,
			TrustedProxies:  trustedProxies,
			RouterService:   routerService(),
			Deployment:      selfDeployment(),
		},
		Store:   st,
		Client:  mgr.GetClient(),
		Reader:  mgr.GetAPIReader(),
		Kube:    clientset,
		Dialer:  dialer,
		Gateway: gateway,
		Backups: backups,
		Events:  api.NewHub(),
		Log:     log.With("component", "api"),
		Static:  staticFiles(opts.webDir, log),
	}
	gateway.Authz = server
	if opts.updateCheck {
		server.Updates = &release.Checker{Current: version, Log: log.With("component", "release")}
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			server.Updates.Run(ctx)
			return nil
		})); err != nil {
			return err
		}
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			server.RunAutoUpdates(ctx)
			return nil
		})); err != nil {
			return err
		}
	}

	informer, err := mgr.GetCache().GetInformer(ctx, &avsysv1.MinecraftServer{})
	if err != nil {
		return err
	}
	if err := server.WatchServers(informer); err != nil {
		return err
	}

	// Runs once the cache has the servers in it.
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.ResumeSaving(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.PinLatest(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunSchedule(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunBin(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunOffsite(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.ReadTemplateSnapshots(ctx)
		// Then the worlds of the library still kept as archives are kept as
		// their own files, one at a time.
		server.UnpackLibrary(ctx)
		// And the datapacks of those kept before they were read are read.
		server.ReadLibraryDatapacks(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunStagedSweep(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunOps(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunContentLook(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunListOlder(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunReach(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunUsage(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.RunPresence(ctx)
		return nil
	})); err != nil {
		return err
	}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		server.ReapBench(ctx)
		return nil
	})); err != nil {
		return err
	}

	httpServer := &http.Server{Addr: opts.httpAddr, Handler: server.Handler(), ReadHeaderTimeout: 10 * time.Second}
	if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
		context.AfterFunc(ctx, func() {
			shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = httpServer.Shutdown(shutdown)
		})
		log.Info("panel listening", "addr", opts.httpAddr, "url", opts.publicURL)
		if err := httpServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
			return err
		}
		return nil
	})); err != nil {
		return err
	}
	if opts.packAddr != "" {
		packServer := &http.Server{Addr: opts.packAddr, Handler: server.PackHandler(), ReadHeaderTimeout: 10 * time.Second}
		if err := mgr.Add(manager.RunnableFunc(func(ctx context.Context) error {
			context.AfterFunc(ctx, func() {
				shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()
				_ = packServer.Shutdown(shutdown)
			})
			log.Info("resource packs served", "addr", opts.packAddr, "url", opts.packURL)
			if err := packServer.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})); err != nil {
			return err
		}
	}
	if opts.sshAddr != "" {
		if err := mgr.Add(listener("ssh gateway", opts.sshAddr, log, gateway.Serve)); err != nil {
			return err
		}
	}
	if opts.routerAddr != "" {
		rt := &router.Router{Client: mgr.GetClient(), Dialer: dialer, Log: log.With("component", "router"), Icon: server.ServerIcon, Verify: server}
		if err := mgr.Add(listener("minecraft router", opts.routerAddr, log, rt.Serve)); err != nil {
			return err
		}
	}

	go func() {
		// Sessions are checked for expiry when used; this only keeps the
		// table from accumulating dead rows.
		for range time.Tick(time.Hour) {
			_ = st.DeleteExpiredSessions(ctx)
		}
	}()
	return mgr.Start(ctx)
}

// installCRDs applies the bundled CRDs, so upgrading the panel also upgrades
// the schema it depends on.
func installCRDs(ctx context.Context, cfg *rest.Config) error {
	c, err := client.New(cfg, client.Options{})
	if err != nil {
		return err
	}
	entries, err := crds.Files.ReadDir(".")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		raw, err := crds.Files.ReadFile(entry.Name())
		if err != nil {
			return err
		}
		obj := &unstructured.Unstructured{}
		if err := yaml.Unmarshal(raw, &obj.Object); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if err := c.Patch(ctx, obj, client.Apply, client.FieldOwner("avsys"), client.ForceOwnership); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
		if err := waitEstablished(ctx, c, obj.GetName()); err != nil {
			return fmt.Errorf("%s: %w", entry.Name(), err)
		}
	}
	return nil
}

// waitEstablished blocks until the API server serves a newly created CRD. On
// a fresh cluster that takes a moment, and starting the controller before
// then fails with "no matches for kind".
func waitEstablished(ctx context.Context, c client.Client, name string) error {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	for {
		crd := &unstructured.Unstructured{}
		crd.SetAPIVersion("apiextensions.k8s.io/v1")
		crd.SetKind("CustomResourceDefinition")
		if err := c.Get(ctx, client.ObjectKey{Name: name}, crd); err == nil {
			conditions, _, _ := unstructured.NestedSlice(crd.Object, "status", "conditions")
			for _, raw := range conditions {
				if cond, ok := raw.(map[string]any); ok && cond["type"] == "Established" && cond["status"] == "True" {
					return nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("CRD %s was not served within a minute", name)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

// listener adapts a Serve(ctx, net.Listener) function to a manager runnable.
func listener(name, addr string, log *slog.Logger, serve func(context.Context, net.Listener) error) manager.Runnable {
	return manager.RunnableFunc(func(ctx context.Context) error {
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		log.Info(name+" listening", "addr", addr)
		return serve(ctx, ln)
	})
}

// staticFiles picks where the web UI is served from: a directory on disk when
// asked (for development), otherwise the copy compiled into the binary.
func staticFiles(dir string, log *slog.Logger) fs.FS {
	if dir != "" {
		return os.DirFS(dir)
	}
	if web.Dist == nil {
		log.Warn("built without the web UI; serving the API only (build with -tags embedweb, or pass --web-dir)")
		return nil
	}
	return web.Dist
}

// annotationsOf reads key=value,... into a map, or nil for none.
func annotationsOf(s string) map[string]string {
	var out map[string]string
	for _, pair := range strings.Split(s, ",") {
		if k, v, ok := strings.Cut(strings.TrimSpace(pair), "="); ok && k != "" {
			if out == nil {
				out = map[string]string{}
			}
			out[k] = v
		}
	}
	return out
}

// routerService is the panel's own Service, which carries the router: in the
// namespace the panel runs in, named avsys or as AVSYS_ROUTER_SERVICE says
// (the chart sets it to the name of the Service it makes).
// selfDeployment is the panel's own Deployment, which it changes to update
// itself: named as its Service is unless AVSYS_DEPLOYMENT says otherwise.
func selfDeployment() types.NamespacedName {
	at := routerService()
	if at.Namespace == "" {
		return at
	}
	return types.NamespacedName{Namespace: at.Namespace, Name: env("deployment", at.Name)}
}

func routerService() types.NamespacedName {
	ns, err := os.ReadFile("/var/run/secrets/kubernetes.io/serviceaccount/namespace")
	if err != nil {
		return types.NamespacedName{}
	}
	return types.NamespacedName{Namespace: strings.TrimSpace(string(ns)), Name: env("router-service", "avsys")}
}
