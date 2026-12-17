package logic

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"l4d2-manager-next/consts"
)

func withMapCloudSyncPaths(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	oldAddons, oldData, oldStorePath := consts.AddonsBasePath, consts.ManagerDataPath, mapCloudSyncStorePath
	consts.AddonsBasePath = filepath.Join(root, "addons")
	consts.ManagerDataPath = filepath.Join(root, "data")
	mapCloudSyncStorePath = func() string { return filepath.Join(consts.ManagerDataPath, "map_cloud_sync.json") }
	if err := os.MkdirAll(consts.AddonsBasePath, 0700); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		consts.AddonsBasePath, consts.ManagerDataPath, mapCloudSyncStorePath = oldAddons, oldData, oldStorePath
	})
	return consts.AddonsBasePath
}

func TestMapCloudSyncConfigMasksSecretAndRequiresPreviewAfterDirectoryChange(t *testing.T) {
	withMapCloudSyncPaths(t)
	config := MapCloudSyncConfig{Enabled: true, URL: "https://cloud.example/dav", Path: "maps", Username: "sync", Password: "secret"}
	public, err := SetMapCloudSyncConfig(config)
	if err != nil {
		t.Fatal(err)
	}
	if public.PasswordSet != true || strings.Contains(fmt.Sprint(public), "secret") {
		t.Fatalf("secret leaked through config: %+v", public)
	}
	store, err := readMapCloudSyncStore()
	if err != nil {
		t.Fatal(err)
	}
	if store.ApprovedKey != "" {
		t.Fatal("new remote directory unexpectedly approved")
	}
	if err := validateMapCloudSyncConfig(MapCloudSyncConfig{Enabled: true, URL: "http://example.com/dav", Path: "maps"}); err == nil {
		t.Fatal("accepted insecure remote WebDAV")
	}
	if err := validateMapCloudSyncConfig(MapCloudSyncConfig{Enabled: true, URL: "https://cloud.example/dav", Path: "../maps"}); err == nil {
		t.Fatal("accepted traversal path")
	}
}

func TestMapCloudSyncRepairsSameSizeContentAndDeletesOnlyOrphanVPK(t *testing.T) {
	addons := withMapCloudSyncPaths(t)
	localContent := []byte("new-content")
	if err := os.WriteFile(filepath.Join(addons, "map.vpk"), localContent, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(addons, "nested.vpk"), []byte("nested"), 0600); err != nil {
		t.Fatal(err)
	}
	remote := map[string][]byte{"map.vpk": []byte("bad-content"), "orphan.vpk": []byte("old"), "keep.txt": []byte("keep")}
	deleted := []string{}
	remoteReads := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dav/maps/" && r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/maps/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype><d:getcontentlength>0</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`)
			for name, data := range remote {
				fmt.Fprintf(w, `<d:response><d:href>/dav/maps/%s</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>%d</d:getcontentlength><d:getlastmodified>Wed, 17 Dec 2026 10:00:00 GMT</d:getlastmodified></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response>`, name, len(data))
			}
			fmt.Fprint(w, `</d:multistatus>`)
			return
		}
		name := filepath.Base(r.URL.Path)
		switch r.Method {
		case http.MethodPut:
			data, _ := os.ReadFile(filepath.Join(addons, name))
			remote[name] = data
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			remoteReads++
			if data, ok := remote[name]; ok {
				_, _ = w.Write(data)
			} else {
				w.WriteHeader(http.StatusNotFound)
			}
		case http.MethodDelete:
			deleted = append(deleted, name)
			delete(remote, name)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()
	config := MapCloudSyncConfig{Enabled: true, URL: server.URL + "/dav", Path: "maps"}
	store := mapCloudSyncStore{Version: mapCloudSyncStateVer, Config: config, ApprovedKey: mapCloudSyncConfigKey(config), Status: MapCloudSyncStatus{Tasks: []MapCloudSyncTask{}}}
	if err := writeMapCloudSyncStore(store); err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewMapCloudSync(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if remoteReads != 0 || len(preview.Uploads) != 1 || preview.Uploads[0].Name != "nested.vpk" ||
		len(preview.Deletes) != 1 || len(preview.Verify) != 1 || preview.Verify[0].Name != "map.vpk" {
		t.Fatalf("unexpected metadata preview: %+v, remote reads=%d", preview, remoteReads)
	}
	if err := runMapCloudSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if string(remote["map.vpk"]) != string(localContent) {
		t.Fatal("same-size changed remote object was not repaired")
	}
	if _, exists := remote["orphan.vpk"]; exists || len(deleted) != 1 || deleted[0] != "orphan.vpk" {
		t.Fatalf("unexpected remote cleanup: deleted=%v remote=%v", deleted, remote)
	}
	if string(remote["keep.txt"]) != "keep" {
		t.Fatal("non-VPK file was modified")
	}
	store, err = readMapCloudSyncStore()
	if err != nil {
		t.Fatal(err)
	}
	if store.Status.LastSuccessAt == nil || store.Status.LastError != "" {
		t.Fatalf("sync status not successful: %+v", store.Status)
	}
	if len(store.Verified) != 2 {
		t.Fatalf("verified file cache missing: %+v", store.Verified)
	}
	readsAfterFirstRun := remoteReads
	preview, err = PreviewMapCloudSync(context.Background())
	if err != nil || len(preview.Verify) != 0 || remoteReads != readsAfterFirstRun {
		t.Fatalf("verified files appeared in preview: %+v, error=%v", preview, err)
	}
	status, err := MapCloudSyncStatusSnapshot()
	if err != nil || len(status.Files) != 2 || status.Files[0].Status != "verified" || status.Files[1].Status != "verified" {
		t.Fatalf("unexpected inventory: %+v, error=%v", status.Files, err)
	}
	if err := runMapCloudSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if remoteReads != readsAfterFirstRun {
		t.Fatalf("unchanged VPKs were reread from cloud: before=%d after=%d", readsAfterFirstRun, remoteReads)
	}
}

func TestMapCloudSyncMalformedRemoteListingFailsClosed(t *testing.T) {
	withMapCloudSyncPaths(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			fmt.Fprint(w, `<d:multistatus xmlns:d="DAV:"></d:multistatus>`)
			return
		}
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()
	client := newMapCloudSyncClient(MapCloudSyncConfig{URL: server.URL + "/dav", Path: "maps"})
	if _, err := client.list(context.Background()); err == nil {
		t.Fatal("accepted incomplete remote listing")
	}
}

func TestMapCloudSyncAuthenticationFailureStopsBeforeRemoteDeletion(t *testing.T) {
	withMapCloudSyncPaths(t)
	deleteRequests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodDelete {
			deleteRequests++
		}
		w.Header().Set("WWW-Authenticate", "Basic")
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	config := MapCloudSyncConfig{Enabled: true, URL: server.URL + "/dav", Path: "maps", Username: "sync", Password: "wrong"}
	if err := writeMapCloudSyncStore(mapCloudSyncStore{Version: mapCloudSyncStateVer, Config: config, ApprovedKey: mapCloudSyncConfigKey(config), Status: MapCloudSyncStatus{Tasks: []MapCloudSyncTask{}}}); err != nil {
		t.Fatal(err)
	}
	if err := runMapCloudSync(context.Background()); err == nil {
		t.Fatal("unauthorized remote was accepted")
	}
	if deleteRequests != 0 {
		t.Fatalf("attempted remote cleanup after auth failure: %d", deleteRequests)
	}
}

func TestMapCloudSyncCanceledRequestReturnsTimeoutError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		<-r.Context().Done()
	}))
	defer server.Close()
	client := newMapCloudSyncClient(MapCloudSyncConfig{URL: server.URL + "/dav", Path: "maps"})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := client.list(ctx); err == nil {
		t.Fatal("canceled WebDAV request returned success")
	}
}

func TestMapCloudSyncDeleteFailureRemainsVisibleAndRetries(t *testing.T) {
	withMapCloudSyncPaths(t)
	remote := map[string][]byte{"orphan.vpk": []byte("old")}
	failDelete := true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dav/maps/" && r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/maps/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response><d:response><d:href>/dav/maps/orphan.vpk</d:href><d:propstat><d:prop><d:resourcetype/><d:getcontentlength>3</d:getcontentlength></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
			return
		}
		if r.Method == http.MethodDelete {
			if failDelete {
				w.WriteHeader(http.StatusServiceUnavailable)
				return
			}
			delete(remote, "orphan.vpk")
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}))
	defer server.Close()
	config := MapCloudSyncConfig{Enabled: true, URL: server.URL + "/dav", Path: "maps"}
	if err := writeMapCloudSyncStore(mapCloudSyncStore{Version: mapCloudSyncStateVer, Config: config, ApprovedKey: mapCloudSyncConfigKey(config), Status: MapCloudSyncStatus{Tasks: []MapCloudSyncTask{}}}); err != nil {
		t.Fatal(err)
	}
	if err := runMapCloudSync(context.Background()); err == nil {
		t.Fatal("delete failure was reported as success")
	}
	store, err := readMapCloudSyncStore()
	if err != nil {
		t.Fatal(err)
	}
	if store.Status.LastError == "" || len(store.Status.Tasks) == 0 || store.Status.Tasks[0].Status != "failed" {
		t.Fatalf("delete failure not persisted: %+v", store.Status)
	}
	failDelete = false
	if err := runMapCloudSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, exists := remote["orphan.vpk"]; exists {
		t.Fatal("retry did not remove orphan")
	}
}

func TestMapCloudSyncUploadFailureIsRetriedByNextFullRun(t *testing.T) {
	addons := withMapCloudSyncPaths(t)
	if err := os.WriteFile(filepath.Join(addons, "retry.vpk"), []byte("payload"), 0600); err != nil {
		t.Fatal(err)
	}
	fail := true
	remote := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/dav/maps/" && r.Method == "PROPFIND" {
			w.WriteHeader(http.StatusMultiStatus)
			w.Header().Set("Content-Type", "application/xml")
			fmt.Fprint(w, `<?xml version="1.0"?><d:multistatus xmlns:d="DAV:"><d:response><d:href>/dav/maps/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop><d:status>HTTP/1.1 200 OK</d:status></d:propstat></d:response></d:multistatus>`)
			return
		}
		name := filepath.Base(r.URL.Path)
		if r.Method == http.MethodPut && fail {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		if r.Method == http.MethodPut {
			remote[name], _ = io.ReadAll(r.Body)
			w.WriteHeader(http.StatusCreated)
			return
		}
		if r.Method == http.MethodGet {
			_, _ = w.Write(remote[name])
			return
		}
		if r.Method == http.MethodDelete {
			delete(remote, name)
			w.WriteHeader(http.StatusNoContent)
			return
		}
	}))
	defer server.Close()
	config := MapCloudSyncConfig{Enabled: true, URL: server.URL + "/dav", Path: "maps"}
	if err := writeMapCloudSyncStore(mapCloudSyncStore{Version: mapCloudSyncStateVer, Config: config, ApprovedKey: mapCloudSyncConfigKey(config), Status: MapCloudSyncStatus{Tasks: []MapCloudSyncTask{}}}); err != nil {
		t.Fatal(err)
	}
	if err := runMapCloudSync(context.Background()); err == nil {
		t.Fatal("failed upload was reported as success")
	}
	fail = false
	if err := runMapCloudSync(context.Background()); err != nil {
		t.Fatal(err)
	}
	if string(remote["retry.vpk"]) != "payload" {
		t.Fatal("retry did not upload failed file")
	}
}
