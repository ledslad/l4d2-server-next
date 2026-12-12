package logic

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/mod/semver"
)

const (
	panelReleaseTTL   = 15 * time.Minute
	panelReleaseRetry = time.Minute
)

type PanelRelease struct {
	Version string `json:"version"`
	URL     string `json:"url"`
}

type panelReleaseLookup struct {
	repository string
	done       chan struct{}
	release    *PanelRelease
	err        error
	expiresAt  time.Time
}

type panelReleaseChecker struct {
	client *http.Client
	mu     sync.Mutex
	lookup *panelReleaseLookup
}

var panelReleases = panelReleaseChecker{client: &http.Client{Timeout: 3 * time.Second}}

func CheckPanelRelease(ctx context.Context, currentVersion string) (*PanelRelease, error) {
	return panelReleases.check(ctx, currentVersion)
}

func (c *panelReleaseChecker) check(ctx context.Context, currentVersion string) (*PanelRelease, error) {
	current := panelSemver(currentVersion)
	if !semver.IsValid(current) {
		return nil, nil
	}
	config, err := GetSiteConfig()
	if err != nil || config.UpdateRepository == "" {
		return nil, err
	}

	c.mu.Lock()
	lookup := c.lookup
	if lookup == nil || lookup.repository != config.UpdateRepository || (!lookup.expiresAt.IsZero() && !time.Now().Before(lookup.expiresAt)) {
		lookup = &panelReleaseLookup{repository: config.UpdateRepository, done: make(chan struct{})}
		c.lookup = lookup
		// The shared request can finish and populate the cache even if one caller leaves.
		go c.refresh(lookup)
	}
	c.mu.Unlock()

	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-lookup.done:
		if lookup.release == nil || semver.Compare(panelSemver(lookup.release.Version), current) <= 0 {
			return nil, lookup.err
		}
		result := *lookup.release
		return &result, nil
	}
}

func (c *panelReleaseChecker) refresh(lookup *panelReleaseLookup) {
	release, err := c.fetch(lookup.repository)
	ttl := panelReleaseTTL
	if err != nil {
		ttl = panelReleaseRetry
	}

	c.mu.Lock()
	lookup.release = release
	lookup.err = err
	lookup.expiresAt = time.Now().Add(ttl)
	close(lookup.done)
	c.mu.Unlock()
}

func (c *panelReleaseChecker) fetch(repository string) (*PanelRelease, error) {
	req, err := http.NewRequest(http.MethodGet, "https://api.github.com/repos/"+repository+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub release API returned HTTP %d", resp.StatusCode)
	}

	var data struct {
		Tag        string `json:"tag_name"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&data); err != nil {
		return nil, fmt.Errorf("decode GitHub release: %w", err)
	}

	tag := panelSemver(data.Tag)
	if data.Draft || data.Prerelease || !semver.IsValid(tag) {
		return nil, nil
	}
	// Community builds use a dated SemVer suffix even for formal GitHub releases.
	if suffix := semver.Prerelease(tag); suffix != "" {
		date, ok := strings.CutPrefix(suffix, "-community.")
		if _, err := time.Parse("20060102", date); !ok || err != nil {
			return nil, nil
		}
	}
	return &PanelRelease{Version: data.Tag, URL: "https://github.com/" + repository + "/releases/tag/" + url.PathEscape(data.Tag)}, nil
}

func panelSemver(version string) string {
	return "v" + strings.TrimPrefix(version, "v")
}
