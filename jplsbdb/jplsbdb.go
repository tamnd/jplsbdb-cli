// Package jplsbdb is the library behind the jplsbdb command line:
// the HTTP client, request shaping, and the typed data models for the
// JPL Small-Body Database API (ssd-api.jpl.nasa.gov).
//
// The Client here is the spine every command shares. It sets a real
// User-Agent, paces requests so a busy session stays polite, and retries the
// transient failures (429 and 5xx) that any public API throws under load.
// Build your endpoint calls and JSON decoding on top of it.
package jplsbdb

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"
)

// DefaultUserAgent identifies the client to the JPL API. A real, honest
// User-Agent is both polite and the thing most likely to keep you unblocked.
const DefaultUserAgent = "jplsbdb-cli/dev (+https://github.com/tamnd/jplsbdb-cli)"

// Host is the site this client talks to, and the host the URI driver in
// domain.go claims.
const Host = "ssd-api.jpl.nasa.gov"

// BaseURL is the root every request is built from.
const BaseURL = "https://" + Host

// Client talks to the JPL Small-Body Database API over HTTP.
type Client struct {
	HTTP      *http.Client
	UserAgent string
	// Rate is the minimum gap between requests. Zero means no pacing.
	Rate    time.Duration
	Retries int

	last time.Time
}

// Config holds overrides for NewClient fields.
type Config struct {
	UserAgent string
	Rate      time.Duration
	Retries   int
	Timeout   time.Duration
}

// DefaultConfig returns the suggested defaults.
func DefaultConfig() Config {
	return Config{
		UserAgent: DefaultUserAgent,
		Rate:      500 * time.Millisecond,
		Retries:   5,
		Timeout:   30 * time.Second,
	}
}

// NewClient returns a Client with sensible defaults: a 30s timeout, a 500ms
// minimum gap between requests, and five retries on transient errors.
func NewClient() *Client {
	return &Client{
		HTTP:      &http.Client{Timeout: 30 * time.Second},
		UserAgent: DefaultUserAgent,
		Rate:      500 * time.Millisecond,
		Retries:   5,
	}
}

// get fetches url and returns the response body. It paces and retries according
// to the client's settings. The caller owns nothing extra; the body is read
// fully and closed here.
func (c *Client) get(ctx context.Context, u string) ([]byte, error) {
	var lastErr error
	for attempt := 0; attempt <= c.Retries; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(backoff(attempt)):
			}
		}
		body, retry, err := c.do(ctx, u)
		if err == nil {
			return body, nil
		}
		lastErr = err
		if !retry {
			return nil, err
		}
	}
	return nil, fmt.Errorf("get %s: %w", u, lastErr)
}

func (c *Client) do(ctx context.Context, u string) (body []byte, retry bool, err error) {
	c.pace()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("User-Agent", c.UserAgent)

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return nil, true, fmt.Errorf("http %d", resp.StatusCode)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("http %d", resp.StatusCode)
	}

	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, true, err
	}
	return b, false, nil
}

// pace blocks until at least Rate has passed since the previous request.
func (c *Client) pace() {
	if c.Rate <= 0 {
		return
	}
	if wait := c.Rate - time.Since(c.last); wait > 0 {
		time.Sleep(wait)
	}
	c.last = time.Now()
}

func backoff(attempt int) time.Duration {
	d := time.Duration(attempt) * 500 * time.Millisecond
	if d > 5*time.Second {
		d = 5 * time.Second
	}
	return d
}

// --- Output types ---

// SmallBody holds the key fields from an SBDB object lookup.
type SmallBody struct {
	FullName      string `kit:"id" json:"full_name"`
	ShortName     string `json:"short_name"`
	OrbitClass    string `json:"orbit_class"`
	SPKID         string `json:"spk_id"`
	Eccentricity  string `json:"eccentricity"`   // from elements where name=="e"
	SemiMajorAxis string `json:"semi_major_axis"` // from elements where name=="a"
	HMagnitude    string `json:"h_magnitude"`     // from phys_par where name=="H"
}

// CloseApproach holds the key fields from one close-approach record.
type CloseApproach struct {
	Designation string `kit:"id" json:"designation"`
	Date        string `json:"date"`         // cd field e.g. "2024-Jan-01 02:47"
	Distance    string `json:"distance_au"`  // dist in AU
	VelocityKms string `json:"velocity_km_s"` // v-inf
	HMagnitude  string `json:"h_magnitude"`  // h
	FullName    string `json:"full_name"`
}

// Fireball holds the key fields from one fireball event record.
type Fireball struct {
	Date     string `kit:"id" json:"date"`
	Energy   string `json:"energy_gwh"`       // energy field (GWh)
	ImpactE  string `json:"impact_energy_kt"` // impact-e (kt)
	Lat      string `json:"lat"`
	Lon      string `json:"lon"`
	Altitude string `json:"altitude_km"`
	Velocity string `json:"velocity_km_s"`
}

// --- raw decode types ---

type sbdbRaw struct {
	Object struct {
		Fullname    string `json:"fullname"`
		Shortname   string `json:"shortname"`
		OrbitClass  struct {
			Name string `json:"name"`
		} `json:"orbit_class"`
		SPKID string `json:"spkid"`
	} `json:"object"`
	Orbit struct {
		Elements []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		} `json:"elements"`
	} `json:"orbit"`
	PhysPar []struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	} `json:"phys_par"`
}

type cadRaw struct {
	Fields []string   `json:"fields"`
	Data   [][]string `json:"data"`
}

type fireballRaw struct {
	Fields []string   `json:"fields"`
	Data   [][]string `json:"data"`
}

// --- API methods ---

// GetSmallBody fetches one small body by name or designation.
func (c *Client) GetSmallBody(ctx context.Context, query string) (*SmallBody, error) {
	u := BaseURL + "/sbdb.api?sstr=" + url.QueryEscape(query) + "&full-prec=true&phys-par=true"
	body, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	var raw sbdbRaw
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("sbdb decode: %w", err)
	}
	sb := &SmallBody{
		FullName:   raw.Object.Fullname,
		ShortName:  raw.Object.Shortname,
		OrbitClass: raw.Object.OrbitClass.Name,
		SPKID:      raw.Object.SPKID,
	}
	for _, el := range raw.Orbit.Elements {
		switch el.Name {
		case "e":
			sb.Eccentricity = el.Value
		case "a":
			sb.SemiMajorAxis = el.Value
		}
	}
	for _, pp := range raw.PhysPar {
		if pp.Name == "H" {
			sb.HMagnitude = pp.Value
			break
		}
	}
	return sb, nil
}

// GetCloseApproaches fetches close-approach records.
func (c *Client) GetCloseApproaches(ctx context.Context, dateMin, dateMax, distMax string, limit int) ([]*CloseApproach, error) {
	u := BaseURL + "/cad.api?date-min=" + url.QueryEscape(dateMin) +
		"&date-max=" + url.QueryEscape(dateMax) +
		"&dist-max=" + url.QueryEscape(distMax) +
		"&sort=date&limit=" + fmt.Sprintf("%d", limit)
	body, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	var raw cadRaw
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("cad decode: %w", err)
	}
	idx := fieldIndex(raw.Fields)
	var out []*CloseApproach
	for _, row := range raw.Data {
		ca := &CloseApproach{
			Designation: safeGet(row, idx, "des"),
			Date:        safeGet(row, idx, "cd"),
			Distance:    safeGet(row, idx, "dist"),
			VelocityKms: safeGet(row, idx, "v-inf"),
			HMagnitude:  safeGet(row, idx, "h"),
			FullName:    safeGet(row, idx, "fullname"),
		}
		out = append(out, ca)
	}
	return out, nil
}

// GetFireballs fetches fireball event records.
func (c *Client) GetFireballs(ctx context.Context, dateMin string, limit int) ([]*Fireball, error) {
	u := BaseURL + "/fireball.api?limit=" + fmt.Sprintf("%d", limit)
	if dateMin != "" {
		u += "&date-min=" + url.QueryEscape(dateMin)
	}
	body, err := c.get(ctx, u)
	if err != nil {
		return nil, err
	}
	var raw fireballRaw
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("fireball decode: %w", err)
	}
	idx := fieldIndex(raw.Fields)
	var out []*Fireball
	for _, row := range raw.Data {
		lat := safeGet(row, idx, "lat")
		latDir := safeGet(row, idx, "lat-dir")
		lon := safeGet(row, idx, "lon")
		lonDir := safeGet(row, idx, "lon-dir")
		// combine lat/lon with direction suffix
		if latDir != "" {
			lat = lat + latDir
		}
		if lonDir != "" {
			lon = lon + lonDir
		}
		fb := &Fireball{
			Date:     safeGet(row, idx, "date"),
			Energy:   safeGet(row, idx, "energy"),
			ImpactE:  safeGet(row, idx, "impact-e"),
			Lat:      lat,
			Lon:      lon,
			Altitude: safeGet(row, idx, "alt"),
			Velocity: safeGet(row, idx, "vel"),
		}
		out = append(out, fb)
	}
	return out, nil
}

// fieldIndex builds a name→column-index map from a fields array.
func fieldIndex(fields []string) map[string]int {
	m := make(map[string]int, len(fields))
	for i, f := range fields {
		m[f] = i
	}
	return m
}

// safeGet returns row[idx[name]] if the index and column exist, else "".
func safeGet(row []string, idx map[string]int, name string) string {
	i, ok := idx[name]
	if !ok || i >= len(row) {
		return ""
	}
	return row[i]
}
