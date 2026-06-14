package jplsbdb

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/tamnd/any-cli/kit"
	"github.com/tamnd/any-cli/kit/errs"
)

// domain.go exposes jplsbdb as a kit Domain: a driver that a multi-domain
// host (ant) enables with a single blank import,
//
//	import _ "github.com/tamnd/jplsbdb-cli/jplsbdb"
//
// exactly as a database/sql program enables a driver with `import _
// "github.com/lib/pq"`. The init below registers it; the host then dereferences
// jplsbdb:// URIs by routing to the operations Register installs. The same
// Domain also builds the standalone jplsbdb binary (see cli.NewApp), so the
// binary and a host share one source of truth.
func init() { kit.Register(Domain{}) }

// Domain is the jplsbdb driver. It carries no state; the per-run client is
// built by the factory Register hands kit.
type Domain struct{}

// Info describes the scheme, the hostnames a pasted link is matched against, and
// the identity reused for the binary's help and version.
func (Domain) Info() kit.DomainInfo {
	return kit.DomainInfo{
		Scheme: "jplsbdb",
		Hosts:  []string{Host},
		Identity: kit.Identity{
			Binary: "jplsbdb",
			Short:  "A command line for the JPL Small-Body Database API.",
			Long: `A command line for the JPL Small-Body Database API.

jplsbdb reads public NASA/JPL small-body data over plain HTTPS, shapes it into
clean records, and prints output that pipes into the rest of your tools. No API
key, nothing to run alongside it.`,
			Site: "https://ssd.jpl.nasa.gov/tools/sbdb_lookup.html",
			Repo: "https://github.com/tamnd/jplsbdb-cli",
		},
	}
}

// Register installs the client factory and every operation onto app.
func (Domain) Register(app *kit.App) {
	app.SetClient(newClient)

	// sbdb: look up one small body by designation or name.
	kit.Handle(app, kit.OpMeta{Name: "sbdb", Group: "read", Single: true,
		Summary:  "Fetch a small body by designation or name (e.g. '1 Ceres', '433')",
		URIType:  "body",
		Resolver: true,
		Args:     []kit.Arg{{Name: "query", Help: "body designation or name e.g. '1 Ceres' or '433'"}}}, sbdb)

	// cad: list close approaches in a date/distance window.
	kit.Handle(app, kit.OpMeta{Name: "cad", Group: "read", List: true,
		Summary: "List close approaches of small bodies to Earth",
		URIType: "date"}, cad)

	// fireball: list fireball/bolide events.
	kit.Handle(app, kit.OpMeta{Name: "fireball", Group: "read", List: true,
		Summary: "List fireball and bolide events detected worldwide",
		URIType: "date"}, fireball)
}

// newClient builds the client from the host-resolved config, so a host and the
// standalone binary pace and identify themselves the same way.
func newClient(_ context.Context, cfg kit.Config) (any, error) {
	c := NewClient()
	if cfg.UserAgent != "" {
		c.UserAgent = cfg.UserAgent
	}
	if cfg.Rate > 0 {
		c.Rate = cfg.Rate
	}
	if cfg.Retries > 0 {
		c.Retries = cfg.Retries
	}
	if cfg.Timeout > 0 {
		c.HTTP.Timeout = cfg.Timeout
	}
	return c, nil
}

// --- inputs ---

type sbdbInput struct {
	Query  string  `kit:"arg" help:"body designation or name e.g. '1 Ceres' or '433'"`
	Client *Client `kit:"inject"`
}

type cadInput struct {
	DateMin string  `kit:"flag" help:"start date YYYY-MM-DD"`
	DateMax string  `kit:"flag" help:"end date YYYY-MM-DD"`
	DistMax string  `kit:"flag" help:"max distance in AU e.g. 0.05" default:"0.05"`
	Limit   int     `kit:"flag,inherit" help:"max results" default:"10"`
	Client  *Client `kit:"inject"`
}

type fireballInput struct {
	DateMin string  `kit:"flag" help:"start date YYYY-MM-DD"`
	Limit   int     `kit:"flag,inherit" help:"max results" default:"10"`
	Client  *Client `kit:"inject"`
}

// --- handlers ---

func sbdb(ctx context.Context, in sbdbInput, emit func(*SmallBody) error) error {
	sb, err := in.Client.GetSmallBody(ctx, in.Query)
	if err != nil {
		return mapErr(err)
	}
	return emit(sb)
}

func cad(ctx context.Context, in cadInput, emit func(*CloseApproach) error) error {
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	distMax := in.DistMax
	if distMax == "" {
		distMax = "0.05"
	}
	results, err := in.Client.GetCloseApproaches(ctx, in.DateMin, in.DateMax, distMax, limit)
	if err != nil {
		return mapErr(err)
	}
	for _, ca := range results {
		if err := emit(ca); err != nil {
			return err
		}
	}
	return nil
}

func fireball(ctx context.Context, in fireballInput, emit func(*Fireball) error) error {
	limit := in.Limit
	if limit <= 0 {
		limit = 10
	}
	results, err := in.Client.GetFireballs(ctx, in.DateMin, limit)
	if err != nil {
		return mapErr(err)
	}
	for _, fb := range results {
		if err := emit(fb); err != nil {
			return err
		}
	}
	return nil
}

// --- Resolver: the URI-native string functions, pure and network-free ---

// numericOrNameRE matches purely numeric designations or "N Name" style.
var numericOrNameRE = regexp.MustCompile(`^\d+(\s+\S+.*)?$`)

// Classify turns any accepted input into the canonical (type, id).
// Purely numeric or "N Name" style inputs map to "body"; date-like inputs map to "date".
func (Domain) Classify(input string) (uriType, id string, err error) {
	input = strings.TrimSpace(input)
	if input == "" {
		return "", "", errs.Usage("empty jplsbdb reference")
	}
	// Check for URL
	if u, parseErr := url.Parse(input); parseErr == nil && (u.Scheme == "http" || u.Scheme == "https") {
		// treat as body lookup by path or query
		if q := u.Query().Get("sstr"); q != "" {
			return "body", q, nil
		}
		return "body", strings.Trim(u.Path, "/"), nil
	}
	// Date-like: YYYY-MM-DD
	dateRE := regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)
	if dateRE.MatchString(input) {
		return "date", input, nil
	}
	// Numeric or name designation
	if numericOrNameRE.MatchString(input) {
		return "body", input, nil
	}
	// Default: treat as body
	return "body", input, nil
}

// Locate is the inverse: the live https URL for a (type, id).
func (Domain) Locate(uriType, id string) (string, error) {
	switch uriType {
	case "body":
		return "https://ssd.jpl.nasa.gov/tools/sbdb_lookup.html#/?sstr=" + url.QueryEscape(id), nil
	case "date":
		return BaseURL + "/fireball.api", nil
	default:
		return "", errs.Usage("jplsbdb has no resource type %q", uriType)
	}
}

// --- helpers ---

// mapErr converts a library error into the kit error kind that carries the right
// exit code.
func mapErr(err error) error {
	return err
}
