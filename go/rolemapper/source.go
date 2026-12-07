// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"sync/atomic"
	"time"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// AttrMappingVersion is the principal attribute that names the mapping a request was mapped with,
// so that the decision log shows it.
const AttrMappingVersion = "guardianRolesMappingVersion"

const (
	defaultInterval = 10 * time.Second
	fetchTimeout    = 5 * time.Second
	maxMappingSize  = 10 << 20
)

// snapshot is a mapping with the version of the source it came from, swapped as one.
type snapshot struct {
	mapping Mapping
	// version is the ETag of the HTTP response or the SHA-256 of the file, empty before the first load.
	version string
}

func (s *snapshot) mapPrincipal(p *enginev1.Principal) error {
	if err := s.mapping.MapPrincipal(p); err != nil {
		if s.version == "" {
			return fmt.Errorf("%w (no mapping loaded yet)", err)
		}
		return fmt.Errorf("%w (mapping version %s)", err, s.version)
	}
	if s.version != "" {
		if p.Attr == nil {
			p.Attr = map[string]*structpb.Value{}
		}
		p.Attr[AttrMappingVersion] = structpb.NewStringValue(s.version)
	}
	return nil
}

// source reads the mapping. load returns nil without an error when the source still has version.
type source interface {
	load(ctx context.Context, version string) (*snapshot, error)
	fmt.Stringer
}

// poll keeps current up to date with src. After an error, current keeps the last mapping.
func poll(src source, current *atomic.Pointer[snapshot], interval time.Duration) {
	for {
		if err := update(context.Background(), src, current); err != nil {
			slog.Error("reading the guardianRoles mapping failed, keeping the last one",
				"source", src, "version", current.Load().version, "error", err)
		}
		time.Sleep(interval)
	}
}

func update(ctx context.Context, src source, current *atomic.Pointer[snapshot]) error {
	s, err := src.load(ctx, current.Load().version)
	if err != nil {
		sourceErrors.Add(ctx, 1)
		return err
	}
	lastSuccessfulRead.Record(ctx, time.Now().Unix())
	if s != nil {
		current.Store(s)
		slog.Info("updated the guardianRoles mapping", "source", src, "version", s.version, "guardianRoles", len(s.mapping))
	}
	return nil
}

type fileSource string

func (s fileSource) String() string { return string(s) }

func (s fileSource) load(_ context.Context, version string) (*snapshot, error) {
	data, err := os.ReadFile(string(s))
	if err != nil {
		return nil, err
	}
	sum := sha256.Sum256(data)
	if v := hex.EncodeToString(sum[:]); v != version {
		m, err := Parse(data)
		if err != nil {
			return nil, err
		}
		return &snapshot{mapping: m, version: v}, nil
	}
	return nil, nil
}

type httpSource struct {
	url    string
	client *http.Client
}

func newHTTPSource(url string) httpSource {
	return httpSource{url: url, client: &http.Client{Timeout: fetchTimeout}}
}

func (s httpSource) String() string { return s.url }

func (s httpSource) load(ctx context.Context, version string) (*snapshot, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	if version != "" {
		req.Header.Set("If-None-Match", version)
	}

	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	switch resp.StatusCode {
	case http.StatusNotModified:
		return nil, nil
	case http.StatusOK:
	default:
		return nil, fmt.Errorf("unexpected status %s", resp.Status)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMappingSize))
	if err != nil {
		return nil, err
	}
	m, err := Parse(body)
	if err != nil {
		return nil, err
	}
	return &snapshot{mapping: m, version: resp.Header.Get("ETag")}, nil
}
