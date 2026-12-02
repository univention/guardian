// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"sync/atomic"
	"testing"
)

const (
	mappingUDM = `{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"name": "udm_ouadmin"}]}}}`
	mappingUMC = `{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"name": "umc_ouadmin"}]}}}`
)

type step struct {
	name    string
	change  func()
	wantErr bool
	want    []string
}

// runSteps applies each change, updates current from src, and checks the roles that my_ouadmin maps to.
// It returns the version of the last mapping.
func runSteps(t *testing.T, src source, steps []step) string {
	t.Helper()
	var current atomic.Pointer[snapshot]
	current.Store(&snapshot{})
	for _, s := range steps {
		s.change()
		err := update(context.Background(), src, &current)
		if (err != nil) != s.wantErr {
			t.Fatalf("%s: err = %v, want error %v", s.name, err, s.wantErr)
		}
		p := principal(t, nil, []any{"my_ouadmin"})
		err = current.Load().mapping.MapPrincipal(p)
		if (err != nil) != (s.want == nil) {
			t.Fatalf("%s: mapping error = %v, want roles %v", s.name, err, s.want)
		}
		if got := p.GetRoles(); err == nil && !slices.Equal(got, s.want) {
			t.Fatalf("%s: roles = %v, want %v", s.name, got, s.want)
		}
	}
	return current.Load().version
}

func TestFileSource(t *testing.T) {
	path := t.TempDir() + "/mapping.json"
	write := func(data string) func() {
		return func() {
			if err := os.WriteFile(path, []byte(data), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}

	runSteps(t, fileSource(path), []step{
		{"missing file", func() {}, true, nil},
		{"first load", write(mappingUDM), false, []string{"udm_ouadmin"}},
		{"unchanged", func() {}, false, []string{"udm_ouadmin"}},
		{"changed", write(mappingUMC), false, []string{"umc_ouadmin"}},
		{"invalid mapping keeps the last one", write(`not json`), true, []string{"umc_ouadmin"}},
		{"removed file keeps the last one", func() { _ = os.Remove(path) }, true, []string{"umc_ouadmin"}},
	})
}

// endpoint serves body with the ETag etag, or status if it isn't 200.
type endpoint struct {
	status      int
	body        string
	etag        string
	notModified int
}

func (e *endpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if e.status != http.StatusOK {
		w.WriteHeader(e.status)
		return
	}
	if e.etag != "" && r.Header.Get("If-None-Match") == e.etag {
		e.notModified++
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("ETag", e.etag)
	_, _ = w.Write([]byte(e.body))
}

func TestHTTPSource(t *testing.T) {
	e := &endpoint{status: http.StatusOK, body: mappingUDM, etag: `"1"`}
	srv := httptest.NewServer(e)
	defer srv.Close()

	version := runSteps(t, newHTTPSource(srv.URL), []step{
		{"first fetch", func() {}, false, []string{"udm_ouadmin"}},
		{"unchanged", func() {}, false, []string{"udm_ouadmin"}},
		{"changed", func() { e.body, e.etag = mappingUMC, `"2"` }, false, []string{"umc_ouadmin"}},
		{"server error keeps the last mapping", func() { e.status = http.StatusInternalServerError }, true, []string{"umc_ouadmin"}},
		{"invalid mapping keeps the last one", func() { e.status, e.body, e.etag = http.StatusOK, `not json`, `"3"` }, true, []string{"umc_ouadmin"}},
	})
	if version != `"2"` {
		t.Errorf("version = %s, want the ETag of the last good response", version)
	}
	if e.notModified != 1 {
		t.Errorf("not modified answers = %d, want 1", e.notModified)
	}
}
