// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sync/atomic"
	"time"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	requestv1 "github.com/cerbos/cerbos/api/genpb/cerbos/request/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// The environment variables that configure where the mapping comes from. Set at most one of EnvFile and EnvURL.
const (
	EnvFile     = "GUARDIAN_ROLE_MAPPING_FILE"
	EnvURL      = "GUARDIAN_ROLE_MAPPING_URL"
	EnvInterval = "GUARDIAN_ROLE_MAPPING_INTERVAL"
)

// UnaryServerInterceptor maps the principal of every decision and playground request
// with the mapping from a file or an HTTP endpoint, polled for changes.
// Without either, requests pass unchanged.
// Cerbos serves HTTP through its gRPC server, so this covers both protocols.
// It must run before request validation, so that the mapped principal is validated.
func UnaryServerInterceptor() (grpc.UnaryServerInterceptor, error) {
	file, url := os.Getenv(EnvFile), os.Getenv(EnvURL)
	if file != "" && url != "" {
		return nil, fmt.Errorf("set either %s or %s, not both", EnvFile, EnvURL)
	}
	if file == "" && url == "" {
		slog.Info("guardianRoles mapping is off", "hint", "set "+EnvFile+" or "+EnvURL)
		return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
			return handler(ctx, req)
		}, nil
	}

	interval := defaultInterval
	if s := os.Getenv(EnvInterval); s != "" {
		d, err := time.ParseDuration(s)
		if err != nil || d <= 0 {
			return nil, fmt.Errorf("invalid %s %q", EnvInterval, s)
		}
		interval = d
	}

	var current atomic.Pointer[snapshot]
	current.Store(&snapshot{})
	var src source
	if file != "" {
		src = fileSource(file)
		// A missing or broken local file is a configuration error, so Cerbos doesn't start.
		if err := update(context.Background(), src, &current); err != nil {
			return nil, fmt.Errorf("reading the guardianRoles mapping: %w", err)
		}
	} else {
		// Cerbos starts without waiting for the endpoint, and maps nothing until the first fetch succeeds.
		src = newHTTPSource(url)
	}

	go poll(src, &current, interval)
	slog.Info("mapping guardianRoles", "source", src, "interval", interval)
	return interceptor(func(p *enginev1.Principal) error {
		return current.Load().mapPrincipal(p)
	}), nil
}

// withPrincipal is every request with a field named principal; protoc-gen-go generates the getter.
type withPrincipal interface {
	GetPrincipal() *enginev1.Principal
}

// principalOf returns the principal of a request, or nil if it has none.
// TestInterceptorCoversEveryMethodWithPrincipal fails when Cerbos adds a request that this misses.
func principalOf(req any) *enginev1.Principal {
	switch r := req.(type) {
	case withPrincipal:
		return r.GetPrincipal()
	case *requestv1.PlaygroundProxyRequest:
		switch p := r.GetProxyRequest().(type) {
		case *requestv1.PlaygroundProxyRequest_CheckResources:
			return p.CheckResources.GetPrincipal()
		case *requestv1.PlaygroundProxyRequest_CheckResourceSet:
			return p.CheckResourceSet.GetPrincipal()
		case *requestv1.PlaygroundProxyRequest_CheckResourceBatch:
			return p.CheckResourceBatch.GetPrincipal()
		case *requestv1.PlaygroundProxyRequest_PlanResources:
			return p.PlanResources.GetPrincipal()
		}
	}
	return nil
}

func interceptor(mapPrincipal func(*enginev1.Principal) error) grpc.UnaryServerInterceptor {
	return func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, handler grpc.UnaryHandler) (any, error) {
		// A request without a principal fails validation after this interceptor.
		if principal := principalOf(req); principal != nil {
			if err := mapPrincipal(principal); err != nil {
				rejectedRequests.Add(ctx, 1)
				return nil, status.Errorf(codes.InvalidArgument, "mapping principal: %v", err)
			}
		}

		return handler(ctx, req)
	}
}
