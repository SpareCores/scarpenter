/*
This Source Code Form is subject to the terms of the Mozilla Public
License, v. 2.0. If a copy of the MPL was not distributed with this
file, You can obtain one at https://mozilla.org/MPL/2.0/.
*/

// Package resources is the vendor-neutral engine behind vendor resources
// (00a section 9, ADR-018): for every resource kind a driver declares, a
// NodeClass says use (brought by the user: IDs per region, a name pattern or a
// tag selector; validated, never modified or deleted), create (managed by
// SCarpenter with a lifecycle) or forbid; with neither, the vendor's own
// default resource is used where it exists and the resource is created
// otherwise. The engine resolves and ensures resources for Create (through the
// ResourceProvider a driver's Prepare receives), checks them per region for
// the NodeClass status and the catalog, creates the preCreate ones, and
// deletes managed resources by their lifecycle (garbage collection) in the
// driver's dependency order.
package resources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/sets"
	"k8s.io/utils/clock"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/karpenter/pkg/events"

	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1"
	"github.com/SpareCores/scarpenter/pkg/apis/v1alpha1/common"
	"github.com/SpareCores/scarpenter/pkg/catalog"
	"github.com/SpareCores/scarpenter/pkg/options"
	"github.com/SpareCores/scarpenter/pkg/unavailable"
	"github.com/SpareCores/scarpenter/pkg/vendors"
	"github.com/SpareCores/scarpenter/pkg/vendors/selector"
)

// Defaults of the options.
const (
	// DefaultTTL is the idle time of an idleTTL resource without a ttl in the
	// NodeClass (--resource-default-ttl).
	DefaultTTL = 24 * time.Hour
	// DefaultPerUseGrace is how long an unused perUse resource is kept, for
	// launches in flight (overview section 10).
	DefaultPerUseGrace = 2 * time.Minute

	// ensureTTL and useTTL are how long a found resource is trusted without
	// asking the vendor again.
	ensureTTL = time.Minute
	useTTL    = 30 * time.Second
	// maxBackoff caps the retry delay of a failing deletion.
	maxBackoff = 10 * time.Minute
)

// Event reasons.
const (
	EventCreated       = "ResourceCreated"
	EventAdopted       = "ResourceAdopted"
	EventDeleted       = "ResourceDeleted"
	EventDeleteFailed  = "ResourceDeleteFailed"
	EventCreateFailed  = "ResourceCreateFailed"
	eventDedupeTimeout = 10 * time.Minute
)

// Options configures the Engine.
type Options struct {
	Registry *vendors.Registry
	// Reader reads the SCNodeClasses (the cached client).
	Reader      client.Reader
	Clock       clock.Clock
	ClusterName string
	// DefaultTTL and PerUseGrace default to DefaultTTL and DefaultPerUseGrace.
	DefaultTTL  time.Duration
	PerUseGrace time.Duration
	// DryRun logs and counts the deletions without making them.
	DryRun   bool
	Recorder events.Recorder
	// DeploymentRef names the object that receives the Events when the
	// resource's NodeClass is gone; nil or a nil result means log only.
	DeploymentRef func() *corev1.ObjectReference
	// Regions returns the regions in use for a vendor (garbage collection lists
	// them every sweep).
	Regions func(vendor string) []string
	// AllRegions returns every region the driver can use: the garbage collector
	// also lists those, every FullSweepEvery-th sweep and after a NodeClass
	// disappeared, so that managed resources of regions that no NodeClass or
	// NodeClaim uses any more are still found by their ownership marker. nil
	// means the regions in use only.
	AllRegions func(vendor string) []string
	// FullSweepEvery is how many sweeps pass between two sweeps of every
	// region (default 10).
	FullSweepEvery int
	// Zones returns the zone names of a region, to expand {zone} patterns of
	// `use` references per zone; nil means they cannot be expanded.
	Zones func(vendor, region string) []string
	// ResolveTTL is how long an answer for a `use` reference is trusted
	// (default 30s; the status check interval is a sensible bound).
	ResolveTTL time.Duration
	// Unavailable is bumped when the readiness of a region changes, so that the
	// catalog drops its cached results; may be nil.
	Unavailable *unavailable.Cache
	// Registerer receives the metrics; nil registers none.
	Registerer prometheus.Registerer
}

// RegionState is whether the resources a NodeClass needs in a region are ready.
type RegionState struct {
	Ready  bool
	Reason string
	// Zones are the zones of a ready region that lack a resource (a {zone}
	// pattern that matches nothing there), with the reason: only their offerings
	// are unavailable.
	Zones map[string]string
}

type regionKey struct{ class, vendor, region string }

// archKey is a region of a class and vendor, for one architecture.
type archKey struct{ class, vendor, region, arch string }

type cachedRefs struct {
	refs  []vendors.ResourceRef
	err   error // a selection error: nothing matched, or too much
	until time.Time
}

type observation struct {
	inUse bool
	last  time.Time
}

type failure struct {
	attempts int
	next     time.Time
	message  string
}

// Engine implements the resource framework. It is safe for concurrent use.
type Engine struct {
	opts    Options
	metrics *metrics

	mu       sync.Mutex
	locks    map[string]*sync.Mutex
	ensured  map[string]cachedRefs // by vendor/kind/region/name
	resolved map[string]cachedRefs // by vendor/kind/region/reference
	touched  map[string]time.Time  // by vendor/id: last launch that required it
	seen     map[string]bool       // by vendor/id: created or adopted by this process
	observed map[string]observation
	failures map[string]*failure
	regions  map[regionKey]RegionState
	// imageGaps are the regions without a boot image per class and vendor (the
	// NodeClass controller's verdict), with the reason code.
	imageGaps map[regionKey]catalog.Code
	// noImage are the architectures that have no boot image in a region and
	// cannot get one (vendors.CodeNoImage).
	noImage map[archKey]bool
	// firstSeen is when this process first saw a managed resource: a restart
	// restarts the idle clock instead of trusting a driver that cannot say
	// when the resource was last used.
	firstSeen map[string]time.Time
	// sweeps counts sweeps; knownClasses are the NodeClasses the last sweep saw;
	// managedKeys are the gauge series set per vendor.
	sweeps       int
	knownClasses sets.Set[string]
	managedKeys  map[string]sets.Set[string]
	// watch are the regions outside the regions in use where a full sweep found
	// managed resources: they are swept every time until they are empty.
	watch map[string]sets.Set[string]
}

// New returns an Engine.
func New(opts Options) *Engine {
	if opts.Clock == nil {
		opts.Clock = clock.RealClock{}
	}
	if opts.DefaultTTL <= 0 {
		opts.DefaultTTL = DefaultTTL
	}
	if opts.PerUseGrace <= 0 {
		opts.PerUseGrace = DefaultPerUseGrace
	}
	if opts.ResolveTTL <= 0 {
		opts.ResolveTTL = useTTL
	}
	if opts.FullSweepEvery <= 0 {
		opts.FullSweepEvery = 10
	}
	return &Engine{
		opts: opts, metrics: newMetrics(opts.Registerer),
		locks: map[string]*sync.Mutex{}, ensured: map[string]cachedRefs{}, resolved: map[string]cachedRefs{},
		touched: map[string]time.Time{}, seen: map[string]bool{}, observed: map[string]observation{},
		failures: map[string]*failure{}, regions: map[regionKey]RegionState{},
		imageGaps: map[regionKey]catalog.Code{}, noImage: map[archKey]bool{},
		firstSeen: map[string]time.Time{}, managedKeys: map[string]sets.Set[string]{},
		watch: map[string]sets.Set[string]{},
	}
}

// managed returns the driver's ManagedResources capability and its kinds.
func (e *Engine) managed(vendor string) (vendors.ManagedResources, map[vendors.ResourceKind]vendors.KindSpec, bool) {
	drv, ok := e.opts.Registry.Driver(vendor)
	if !ok {
		return nil, nil, false
	}
	mr, ok := drv.(vendors.ManagedResources)
	if !ok {
		return nil, nil, false
	}
	kinds := map[vendors.ResourceKind]vendors.KindSpec{}
	for _, k := range mr.Kinds() {
		kinds[k.Kind] = k
	}
	return mr, kinds, true
}

func (e *Engine) lock(vendor string, kind vendors.ResourceKind, region string) *sync.Mutex {
	k := vendor + "/" + string(kind) + "/" + region
	e.mu.Lock()
	defer e.mu.Unlock()
	m := e.locks[k]
	if m == nil {
		m = &sync.Mutex{}
		e.locks[k] = m
	}
	return m
}

// Provider returns the ResourceProvider of a launch into the region of the
// vendor with the NodeClass's configuration.
// zone is the zone of the launch attempt, used for {zone} patterns when a
// request names none.
func (e *Engine) Provider(nc *v1alpha1.SCNodeClass, vendor, region, zone string) vendors.ResourceProvider {
	return &provider{e: e, nc: nc, vendor: vendor, region: region, zone: zone}
}

type provider struct {
	e      *Engine
	nc     *v1alpha1.SCNodeClass
	vendor string
	region string
	zone   string
}

// Require implements vendors.ResourceProvider.
func (p *provider) Require(ctx context.Context, req vendors.ResourceRequest) ([]vendors.ResourceRef, error) {
	return p.e.require(ctx, p.nc, p.vendor, p.region, p.zone, req)
}

func missing(format string, args ...any) error {
	return vendors.NewError(vendors.Unsupported, vendors.CodeResourceMissing, fmt.Errorf(format, args...))
}

func forbidden(format string, args ...any) error {
	return vendors.NewError(vendors.Unsupported, vendors.CodeResourceForbidden, fmt.Errorf(format, args...))
}

// useContext is the placeholder context of a `use` block in a region and zone:
// the NodeClass's name and channel, and the vendor's own architecture spelling.
func (e *Engine) useContext(nc *v1alpha1.SCNodeClass, vendor, region, zone string) selector.Context {
	x := selector.Context{Region: region, Zone: zone, NodeClass: nc.Name, Channel: string(nc.Spec.Flatcar.Channel),
		Version: nc.Spec.Flatcar.Version}
	if drv, ok := e.opts.Registry.Driver(vendor); ok {
		if an, ok := drv.(vendors.ArchNamer); ok {
			x.VendorArch = an.VendorArch
		}
	}
	return x
}

// useRefFor builds the selector of a `use` block for the region and zone: the
// region's IDs gathered (the key "*" and the region's), the placeholders
// expanded and the kind's default select applied. A block that selects nothing
// is an error here: an empty UseRef would mean the vendor's default.
func (e *Engine) useRefFor(
	nc *v1alpha1.SCNodeClass, mr vendors.ManagedResources, vendor string, kind vendors.ResourceKind,
	u *common.ResourceUse, region, zone string,
) (vendors.UseRef, error) {
	return selector.Build(u, e.useContext(nc, vendor, region, zone), mr.Selectors()[kind])
}

// isSelection says that err is a selector that selected nothing, or too much:
// a verdict about the region, not a failure of the vendor call.
func isSelection(err error) bool {
	_, none := errors.AsType[*selector.NoMatchError](err)
	_, many := errors.AsType[*selector.AmbiguousError](err)
	return none || many
}

func isAmbiguous(err error) bool {
	_, many := errors.AsType[*selector.AmbiguousError](err)
	return many
}

func describe(ref vendors.UseRef) string {
	var parts []string
	if len(ref.IDs) > 0 {
		parts = append(parts, "IDs "+strings.Join(ref.IDs, ", "))
	}
	if ref.Name != "" {
		parts = append(parts, "the name "+ref.Name)
	}
	if len(ref.Tags) > 0 {
		parts = append(parts, fmt.Sprintf("the tags %v", ref.Tags))
	}
	if len(ref.Filters) > 0 || ref.Expression != "" || !reflect.DeepEqual(ref.Match, common.ResourceMatch{}) {
		parts = append(parts, "the match, filters or expression")
	}
	if len(parts) == 0 {
		return "the vendor's default"
	}
	return strings.Join(parts, " and ")
}

// resolve asks the driver for existing resources, trusting a recent answer. A
// selector that selects nothing, or too much, is returned as its typed error
// and cached like an answer.
func (e *Engine) resolve(
	ctx context.Context, mr vendors.ManagedResources, vendor string, kind vendors.ResourceKind, region string,
	ref vendors.UseRef,
) ([]vendors.ResourceRef, error) {
	enc, _ := json.Marshal(ref)
	scope := region
	if mr.Selectors()[kind].Global {
		scope = selector.RegionAll // one listing serves every region
	}
	return e.cached(fmt.Sprintf("%s/%s/%s/%s", vendor, kind, scope, enc), func() ([]vendors.ResourceRef, error) {
		return mr.Resolve(ctx, kind, region, ref)
	})
}

// cached returns the answer of fn for the key, trusting one younger than
// ResolveTTL; a selection error (nothing matched, or too much) is an answer, a
// failure of the vendor call is not and is not kept.
func (e *Engine) cached(key string, fn func() ([]vendors.ResourceRef, error)) ([]vendors.ResourceRef, error) {
	now := e.opts.Clock.Now()
	e.mu.Lock()
	if c, ok := e.resolved[key]; ok && now.Before(c.until) {
		e.mu.Unlock()
		return c.refs, c.err
	}
	e.mu.Unlock()
	refs, err := fn()
	if err != nil && !isSelection(err) {
		return nil, err
	}
	e.mu.Lock()
	e.resolved[key] = cachedRefs{refs: refs, err: err, until: now.Add(e.opts.ResolveTTL)}
	e.mu.Unlock()
	return refs, err
}

// errNoMatch marks the verdict that a reference matches nothing in the region (or in
// the network of the launch), with the reason.
var errNoMatch = errors.New("no match")

// resolveUse resolves a reference for a launch, within the launch's networks. A
// reference that selects nothing wraps errNoMatch.
func (e *Engine) resolveUse(
	ctx context.Context, in orderIn, ref vendors.UseRef, req vendors.ResourceRequest,
) ([]vendors.ResourceRef, error) {
	refs, err := e.resolve(ctx, in.mr, in.vendor, req.Kind, in.region, ref)
	var none error
	switch {
	case isSelection(err):
		none = err
	case err != nil:
		return nil, err
	case len(refs) == 0:
		none = fmt.Errorf("nothing matches %s", describe(ref))
	}
	if none == nil {
		if refs = in.inNetworks(refs); len(refs) == 0 {
			none = fmt.Errorf("nothing matches %s%s", describe(ref), networkNote(in.networks))
		}
	}
	if none != nil {
		return nil, fmt.Errorf("%w: no %s in %s: %v", errNoMatch, req.Kind, in.region, none)
	}
	return refs, nil
}

// missingUse is the error of a reference that matches nothing. gate says whether
// that makes the whole region unavailable: not a reference of a profile (it
// concerns that placement only), not a per-zone pattern (the other zones of the
// region are fine), and not a constraint of the launch's network (the launch's
// zone only).
func (e *Engine) missingUse(
	nc *v1alpha1.SCNodeClass, in orderIn, cause error, gate bool, zone, launchZone, reqZone string,
	fail func(error) error,
) error {
	err := missing("%s", strings.TrimPrefix(cause.Error(), errNoMatch.Error()+": "))
	if gate && len(in.networks) == 0 {
		return fail(err)
	}
	if zone == "" && len(in.networks) > 0 {
		zone = reqZone
		if zone == "" {
			zone = launchZone
		}
	}
	if zone != "" {
		// Only this zone lacks the resource.
		e.setZoneMissing(nc.Name, in.vendor, in.region, zone, err.Error())
	}
	if zone != "" || len(in.networks) > 0 {
		return vendors.NewError(vendors.Unsupported, vendors.CodeResourceMissingInZone, err)
	}
	return err
}

func (e *Engine) require(
	ctx context.Context, nc *v1alpha1.SCNodeClass, vendor, region, launchZone string, req vendors.ResourceRequest,
) ([]vendors.ResourceRef, error) {
	mr, kinds, ok := e.managed(vendor)
	if !ok {
		return nil, vendors.Errorf(vendors.Fatal, "the driver of %s has no managed resources", vendor)
	}
	spec, ok := kinds[req.Kind]
	if !ok {
		return nil, vendors.Errorf(vendors.Fatal, "the driver of %s has no resource kind %q", vendor, req.Kind)
	}
	cfgs, err := options.ResourceConfig(nc, vendor)
	if err != nil {
		return nil, vendors.NewError(vendors.Fatal, "ResourceConfig", err)
	}
	var cfg common.Resource
	if c, ok := cfgs[string(req.Kind)]; ok {
		cfg = c
	}

	drv, _ := e.opts.Registry.Driver(vendor)
	// A missing resource makes the region's offerings unavailable until it
	// shows up (the status controller re-evaluates).
	fail := func(err error) error {
		e.setRegion(nc.Name, vendor, region, RegionState{Reason: fmt.Sprintf("%s: %v", req.Kind, err)})
		return err
	}
	var networks []string
	if req.Network != "" {
		networks = []string{req.Network}
	}
	in := orderIn{nc: nc, drv: drv, mr: mr, vendor: vendor, spec: spec, region: region, settings: req.Settings,
		networks: networks}
	useRef := func(ref vendors.UseRef, gate bool, zone string) ([]vendors.ResourceRef, error) {
		refs, err := e.resolveUse(ctx, in, ref, req)
		if err == nil {
			return refs, nil
		}
		if !errors.Is(err, errNoMatch) {
			return nil, err
		}
		return nil, e.missingUse(nc, in, err, gate, zone, launchZone, req.Zone, fail)
	}

	switch {
	case req.Use != nil:
		return useRef(*req.Use, false, "")
	case cfg.Use != nil:
		// {zone} is the zone of the launch; the name of a managed resource uses
		// only the zone the driver asks for.
		zone := req.Zone
		if zone == "" {
			zone = launchZone
		}
		perZone := selector.UsesZone(cfg.Use)
		if !perZone {
			zone = ""
		}
		ref, err := e.useRefFor(nc, mr, vendor, req.Kind, cfg.Use, region, zone)
		if err != nil {
			return nil, fail(missing("%s in %s: %v", req.Kind, region, err))
		}
		in.constrain(&ref, mr.Selectors()[req.Kind])
		if perZone {
			return useRef(ref, false, zone)
		}
		return useRef(ref, true, "")
	case cfg.Create == nil:
		// Neither use nor create (or forbid): the opt-in tag, then the vendor's
		// default, as found (ADR-022); creation, unless forbidden, comes last.
		res, err := e.discoverAndDefault(ctx, in, cfg.Forbid)
		switch {
		case isSelection(err): // an ambiguous opt-in is a failure, not a fall-through
			return nil, fail(missing("%v", err))
		case err != nil:
			return nil, err
		case len(res.refs) > 0:
			return res.refs, nil
		case spec.Optional:
			// Nothing provides an optional kind: the launch goes without it.
			return nil, nil
		case cfg.Forbid:
			return nil, fail(forbidden("%s", failureMessage(req.Kind, region, res.tried, "creating it is forbidden")))
		}
	}
	// Step 4. SEAM (plan 14, A1): a kind that is never created (images) ends at the
	// failure of step 5 here instead; see order.go.
	ref, err := e.ensure(ctx, nc, mr, vendor, region, spec, req)
	if err != nil {
		return nil, err
	}
	return []vendors.ResourceRef{ref}, nil
}

// ensure finds or creates the managed resource, serialised per (vendor, kind,
// region): the launches that need it wait for the first one's result.
func (e *Engine) ensure(
	ctx context.Context, nc *v1alpha1.SCNodeClass, mr vendors.ManagedResources, vendor, region string,
	spec vendors.KindSpec, req vendors.ResourceRequest,
) (vendors.ResourceRef, error) {
	// The create parameters are part of the identity: a changed strategy must
	// not adopt the group of the old one.
	key := req.Key
	if len(req.Params) > 0 {
		sum := sha256.Sum256(req.Params)
		key += "|" + hex.EncodeToString(sum[:])[:8]
	}
	name := ResourceName(e.opts.ClusterName, spec.Kind, region, req.Zone, key)
	mu := e.lock(vendor, spec.Kind, region)
	mu.Lock()
	defer mu.Unlock()

	ck := vendor + "/" + string(spec.Kind) + "/" + region + "/" + name
	now := e.opts.Clock.Now()
	e.mu.Lock()
	if c, ok := e.ensured[ck]; ok && now.Before(c.until) && len(c.refs) == 1 {
		ref := c.refs[0]
		e.touched[vendor+"/"+ref.ID] = now
		e.mu.Unlock()
		return ref, nil
	}
	e.mu.Unlock()

	tags := map[vendors.TagKey]string{
		vendors.TagCluster: e.opts.ClusterName, vendors.TagNodeClass: nc.Name,
		vendors.TagManagedBy: vendors.ManagedByValue, vendors.TagResource: string(spec.Kind),
	}
	ref, created, err := mr.Ensure(ctx, spec.Kind, region, vendors.CreateSpec{
		Name: name, Zone: req.Zone, Tags: tags, ExtraTags: nc.Spec.Tags, Params: req.Params,
	})
	if err != nil {
		e.metrics.operation(vendor, spec.Kind, region, opCreate, resultError)
		e.event(ctx, nc.Name, corev1.EventTypeWarning, EventCreateFailed,
			fmt.Sprintf("creating the %s %s in %s failed: %v", spec.Kind, name, region, err), name)
		return vendors.ResourceRef{}, err
	}
	ref.Managed = true
	e.mu.Lock()
	first := !e.seen[vendor+"/"+ref.ID]
	e.seen[vendor+"/"+ref.ID] = true
	e.ensured[ck] = cachedRefs{refs: []vendors.ResourceRef{ref}, until: now.Add(ensureTTL)}
	e.touched[vendor+"/"+ref.ID] = now
	e.mu.Unlock()
	switch {
	case created:
		e.metrics.operation(vendor, spec.Kind, region, opCreate, resultOK)
		e.event(ctx, nc.Name, corev1.EventTypeNormal, EventCreated,
			fmt.Sprintf("created the %s %s (%s) in %s", spec.Kind, name, ref.ID, region), name)
		log.FromContext(ctx).Info("created a managed resource", "vendor", vendor, "kind", spec.Kind, "region", region,
			"name", name, "id", ref.ID)
	case first:
		e.metrics.operation(vendor, spec.Kind, region, opAdopt, resultOK)
		e.event(ctx, nc.Name, corev1.EventTypeNormal, EventAdopted,
			fmt.Sprintf("adopted the existing %s %s (%s) in %s", spec.Kind, name, ref.ID, region), name)
		log.FromContext(ctx).Info("adopted a managed resource", "vendor", vendor, "kind", spec.Kind, "region", region,
			"name", name, "id", ref.ID)
	}
	return ref, nil
}

var (
	camel     = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	unsafeRun = regexp.MustCompile(`[^a-z0-9-]+`)
)

func slug(s string) string {
	return strings.Trim(unsafeRun.ReplaceAllString(strings.ToLower(camel.ReplaceAllString(s, "$1-$2")), "-"), "-")
}

// ResourceName is the deterministic name of a managed resource,
// scarpenter-<cluster>-<kind>-<region>, with a hash of the zone and key
// appended for resources that are not shared per region (00a section 9.2).
func ResourceName(cluster string, kind vendors.ResourceKind, region, zone, key string) string {
	name := NamePrefix(cluster) + slug(string(kind)) + "-" + slug(region)
	suffix := ""
	if zone != "" || key != "" {
		sum := sha256.Sum256([]byte(zone + "\x00" + key))
		suffix = "-" + hex.EncodeToString(sum[:])[:10]
	}
	if len(name)+len(suffix) > maxNameLength {
		// The strictest vendors (GCP) allow 63 characters: shorten the middle and
		// keep it unique with a hash of what was cut.
		sum := sha256.Sum256([]byte(name))
		keep := maxNameLength - len(suffix) - 9
		name = strings.TrimRight(name[:keep], "-") + "-" + hex.EncodeToString(sum[:])[:8]
	}
	return name + suffix
}

// maxNameLength is the longest name of a managed resource.
const maxNameLength = 63

// NamePrefix is what the name of every managed resource of the cluster starts
// with.
func NamePrefix(cluster string) string { return "scarpenter-" + clusterSlug(cluster) + "-" }

// maxClusterSlug keeps names within the 63 characters of the strictest vendors
// (GCP): a longer cluster name is truncated and a hash of the whole keeps it
// unique.
const maxClusterSlug = 20

func clusterSlug(cluster string) string {
	s := slug(cluster)
	if len(s) <= maxClusterSlug {
		return s
	}
	sum := sha256.Sum256([]byte(cluster))
	return strings.TrimRight(s[:maxClusterSlug-7], "-") + "-" + hex.EncodeToString(sum[:])[:6]
}

func (e *Engine) setRegion(class, vendor, region string, st RegionState) {
	k := regionKey{class, vendor, region}
	e.mu.Lock()
	old, had := e.regions[k]
	e.regions[k] = st
	e.mu.Unlock()
	if (!had || old.Ready != st.Ready || !maps.Equal(old.Zones, st.Zones)) && e.opts.Unavailable != nil {
		e.opts.Unavailable.Bump()
	}
}

// setZoneMissing marks one zone of a region unavailable for the class.
func (e *Engine) setZoneMissing(class, vendor, region, zone, reason string) {
	k := regionKey{class, vendor, region}
	e.mu.Lock()
	st := e.regions[k]
	if st.Zones[zone] == reason {
		e.mu.Unlock()
		return
	}
	zones := map[string]string{zone: reason}
	maps.Copy(zones, st.Zones)
	zones[zone] = reason
	if _, known := e.regions[k]; !known {
		st.Ready = true
	}
	st.Zones = zones
	e.regions[k] = st
	e.mu.Unlock()
	if e.opts.Unavailable != nil {
		e.opts.Unavailable.Bump()
	}
}

// SetRegionState records whether the resources the class needs in the region
// are ready (the status controller's verdict).
func (e *Engine) SetRegionState(class, vendor, region string, st RegionState) {
	e.setRegion(class, vendor, region, st)
}

// RegionState returns the recorded state; ok is false before the first check.
func (e *Engine) RegionState(class, vendor, region string) (RegionState, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	st, ok := e.regions[regionKey{class, vendor, region}]
	return st, ok
}

// UnavailableFor implements catalog.ClassGate: the offerings of a region whose
// required resources are missing or forbidden are unavailable.
func (e *Engine) UnavailableFor(class, vendor, _, arch, region, zone, _ string) (catalog.Reason, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.noImage[archKey{class, vendor, region, arch}] {
		return catalog.Reason{Code: catalog.NoImage, Detail: arch}, true
	}
	if code, gap := e.imageGaps[regionKey{class, vendor, region}]; gap {
		return catalog.Reason{Code: code, Detail: region}, true
	}
	st, ok := e.regions[regionKey{class, vendor, region}]
	if !ok {
		return catalog.Reason{}, false
	}
	if !st.Ready {
		return catalog.Reason{Code: catalog.RegionNotReady, Detail: region}, true
	}
	if _, zoneMissing := st.Zones[zone]; zoneMissing {
		return catalog.Reason{Code: catalog.ZoneMissingResource, Detail: zone}, true
	}
	return catalog.Reason{}, false
}

// SetImageGaps records the regions of the class and vendor that have no boot
// image, with the reason code (catalog.ImageGap, or catalog.ImageCopyPending
// while a copy is on its way); their offerings are unavailable (overview
// section 9). A nil or empty map clears them.
func (e *Engine) SetImageGaps(class, vendor string, gaps map[string]catalog.Code) {
	e.mu.Lock()
	changed := false
	for k := range e.imageGaps {
		if k.class == class && k.vendor == vendor {
			if _, still := gaps[k.region]; !still {
				delete(e.imageGaps, k)
				changed = true
			}
		}
	}
	for region, code := range gaps {
		k := regionKey{class, vendor, region}
		if e.imageGaps[k] != code {
			e.imageGaps[k] = code
			changed = true
		}
	}
	e.mu.Unlock()
	if changed && e.opts.Unavailable != nil {
		e.opts.Unavailable.Bump()
	}
}

// SetNoImage records the regions and architectures of the class and vendor whose
// image status says no image can exist (reason vendors.CodeNoImage); the
// offerings of types of that architecture there are unavailable with
// catalog.NoImage. Other entries are ignored. An empty list clears them.
func (e *Engine) SetNoImage(class, vendor string, images []v1alpha1.ImageStatus) {
	want := map[archKey]bool{}
	for _, img := range images {
		if !img.Ready && img.Reason == vendors.CodeNoImage {
			want[archKey{class, vendor, img.Region, img.Arch}] = true
		}
	}
	e.mu.Lock()
	changed := false
	for k := range e.noImage {
		if k.class == class && k.vendor == vendor && !want[k] {
			delete(e.noImage, k)
			changed = true
		}
	}
	for k := range want {
		if !e.noImage[k] {
			e.noImage[k] = true
			changed = true
		}
	}
	e.mu.Unlock()
	if changed && e.opts.Unavailable != nil {
		e.opts.Unavailable.Bump()
	}
}

// ForgetClass drops what the engine knows about a deleted NodeClass.
func (e *Engine) ForgetClass(class string) {
	e.mu.Lock()
	changed := false
	for k := range e.imageGaps {
		if k.class == class {
			delete(e.imageGaps, k)
			changed = true
		}
	}
	for k := range e.noImage {
		if k.class == class {
			delete(e.noImage, k)
			changed = true
		}
	}
	for k := range e.regions {
		if k.class == class {
			delete(e.regions, k)
			changed = true
		}
	}
	e.mu.Unlock()
	if changed && e.opts.Unavailable != nil {
		e.opts.Unavailable.Bump()
	}
}

func (e *Engine) event(ctx context.Context, class, typ, reason, msg string, dedupe ...string) {
	if e.opts.Recorder == nil {
		return
	}
	evt := events.Event{
		Type: typ, Reason: reason, Message: msg,
		DedupeValues: append([]string{reason, class}, dedupe...), DedupeTimeout: eventDedupeTimeout,
	}
	if class != "" && e.opts.Reader != nil {
		nc := &v1alpha1.SCNodeClass{}
		if err := e.opts.Reader.Get(ctx, types.NamespacedName{Name: class}, nc); err == nil {
			evt.InvolvedObject = nc
			e.opts.Recorder.Publish(evt)
			return
		}
	}
	if e.opts.DeploymentRef != nil {
		if ref := e.opts.DeploymentRef(); ref != nil {
			evt.InvolvedObject = ref
			e.opts.Recorder.Publish(evt)
		}
	}
}
