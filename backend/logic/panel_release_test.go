package logic

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type panelReleaseTransport func(*http.Request) (*http.Response, error)

func (transport panelReleaseTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func TestPanelReleaseUpdate(t *testing.T) {
	t.Setenv("L4D2_MANAGER_UPDATE_REPOSITORY", DefaultUpdateRepository)
	const stableRelease = `{"tag_name":"v1.10.0","draft":false,"prerelease":false}`
	for _, tt := range []struct {
		name    string
		current string
		payload string
		want    bool
	}{
		{name: "numeric comparison", current: "v1.9.9", payload: stableRelease, want: true},
		{name: "version without v", current: "1.9.9", payload: stableRelease, want: true},
		{name: "promote installed prerelease", current: "v1.10.0-rc.1", payload: stableRelease, want: true},
		{name: "equal", current: "1.10.0", payload: stableRelease},
		{name: "installed version is newer", current: "v2.0.0", payload: stableRelease},
		{name: "development build", current: "Dev", payload: stableRelease},
		{name: "marked prerelease", current: "1.9.9", payload: `{"tag_name":"v1.10.0","prerelease":true}`},
		{name: "prerelease tag", current: "1.9.9", payload: `{"tag_name":"v1.10.0-rc.1"}`},
		{name: "invalid community date", current: "1.9.9", payload: `{"tag_name":"v1.10.0-community.20260230"}`},
		{name: "community preview", current: "1.9.9", payload: `{"tag_name":"v1.10.0-community.20261212-rc.1"}`},
		{name: "community marked prerelease", current: "1.9.9", payload: `{"tag_name":"v1.10.0-community.20261212","prerelease":true}`},
		{name: "draft", current: "1.9.9", payload: `{"tag_name":"v1.10.0","draft":true}`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var requests atomic.Int32
			checker := panelReleaseChecker{client: &http.Client{
				Transport: panelReleaseTransport(func(req *http.Request) (*http.Response, error) {
					requests.Add(1)
					if req.Method != http.MethodGet || req.URL.String() != "https://api.github.com/repos/ledslad/l4d2-server-next/releases/latest" {
						t.Errorf("unexpected upstream request: %s %s", req.Method, req.URL)
					}
					return &http.Response{
						StatusCode: http.StatusOK,
						Body:       io.NopCloser(strings.NewReader(tt.payload)),
					}, nil
				}),
			}}

			got, err := checker.check(t.Context(), tt.current)
			if err != nil || (got != nil) != tt.want {
				t.Fatalf("check = %v, %v, want update: %v", got, err, tt.want)
			}
			if got != nil && (got.Version != "v1.10.0" || got.URL != "https://github.com/ledslad/l4d2-server-next/releases/tag/v1.10.0") {
				t.Fatalf("unexpected update: %+v", got)
			}
			if tt.current == "Dev" && requests.Load() != 0 {
				t.Fatal("a development build triggered an upstream request")
			}
		})
	}
}

func TestPanelCommunityReleaseFollowsSiteConfig(t *testing.T) {
	const tag = "v1.16.11-community.20261212"
	var requests atomic.Int32
	checker := panelReleaseChecker{client: &http.Client{
		Transport: panelReleaseTransport(func(req *http.Request) (*http.Response, error) {
			requests.Add(1)
			return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"tag_name":"` + tag + `"}`))}, nil
		}),
	}}
	for _, repo := range []string{DefaultUpdateRepository, "example/next"} {
		t.Setenv("L4D2_MANAGER_UPDATE_REPOSITORY", repo)
		got, err := checker.check(t.Context(), "v1.16.11-community.20261211")
		if err != nil || got == nil || got.Version != tag || got.URL != "https://github.com/"+repo+"/releases/tag/"+tag {
			t.Fatalf("repository %s: update=%v err=%v", repo, got, err)
		}
		if got, err := checker.check(t.Context(), tag); got != nil || err != nil {
			t.Fatalf("same version: update=%v err=%v", got, err)
		}
	}
	t.Setenv("L4D2_MANAGER_UPDATE_REPOSITORY", "")
	if got, err := checker.check(t.Context(), "v1.0.0"); got != nil || err != nil || requests.Load() != 2 {
		t.Fatalf("disabled: update=%v err=%v requests=%d", got, err, requests.Load())
	}
}

func TestPanelReleaseSharesRequestAfterCallerCancels(t *testing.T) {
	t.Setenv("L4D2_MANAGER_UPDATE_REPOSITORY", DefaultUpdateRepository)
	firstRequestStarted := make(chan struct{})
	unblockResponse := make(chan struct{})
	defer func() {
		select {
		case <-unblockResponse:
		default:
			close(unblockResponse)
		}
	}()
	var requests atomic.Int32
	checker := panelReleaseChecker{client: &http.Client{
		Transport: panelReleaseTransport(func(req *http.Request) (*http.Response, error) {
			if requests.Add(1) == 1 {
				close(firstRequestStarted)
			}
			<-unblockResponse
			return &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v1.10.0"}`)),
			}, nil
		}),
	}}

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstResult := make(chan error, 1)
	go func() {
		_, err := checker.check(ctx, "v1.9.0")
		firstResult <- err
	}()

	<-firstRequestStarted
	cancel()
	if err := <-firstResult; !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled caller received %v", err)
	}

	close(unblockResponse)
	for _, version := range []string{"v1.9.0", "v1.8.0"} {
		if update, err := checker.check(t.Context(), version); update == nil || err != nil {
			t.Fatalf("check after cancellation = %v, %v", update, err)
		}
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("upstream requests = %d, want 1", got)
	}
}

func TestPanelReleaseCachesUpstreamFailure(t *testing.T) {
	t.Setenv("L4D2_MANAGER_UPDATE_REPOSITORY", DefaultUpdateRepository)
	var requests atomic.Int32
	checker := panelReleaseChecker{client: &http.Client{
		Transport: panelReleaseTransport(func(req *http.Request) (*http.Response, error) {
			if requests.Add(1) == 1 {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       io.NopCloser(strings.NewReader(`{"tag_name":"v1.10.0"}`)),
				}, nil
			}
			return &http.Response{
				StatusCode: http.StatusServiceUnavailable,
				Body:       http.NoBody,
			}, nil
		}),
	}}

	if update, err := checker.check(t.Context(), "v1.9.0"); update == nil || err != nil {
		t.Fatalf("initial check = %v, %v", update, err)
	}
	checker.mu.Lock()
	checker.lookup.expiresAt = time.Now().Add(-time.Second)
	checker.mu.Unlock()

	for range 2 {
		if update, err := checker.check(t.Context(), "v1.9.0"); update != nil || err == nil {
			t.Fatalf("failed check returned %v, %v", update, err)
		}
	}
	if got := requests.Load(); got != 2 {
		t.Fatalf("upstream requests = %d, want 2", got)
	}
}
