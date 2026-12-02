// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"context"
	"errors"
	"os"
	"slices"
	"testing"

	enginev1 "github.com/cerbos/cerbos/api/genpb/cerbos/engine/v1"
	requestv1 "github.com/cerbos/cerbos/api/genpb/cerbos/request/v1"
	svcv1 "github.com/cerbos/cerbos/api/genpb/cerbos/svc/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
)

func call(mapPrincipal func(*enginev1.Principal) error, req any) (handlerCalled bool, err error) {
	_, err = interceptor(mapPrincipal)(context.Background(), req, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) {
		handlerCalled = true
		return nil, nil
	})
	return handlerCalled, err
}

// principalPaths returns the paths to principal fields in msg, up to two levels deep,
// which reaches the requests wrapped by PlaygroundProxyRequest.
func principalPaths(msg protoreflect.MessageDescriptor, depth int) [][]protoreflect.FieldDescriptor {
	principalName := (&enginev1.Principal{}).ProtoReflect().Descriptor().FullName()
	var paths [][]protoreflect.FieldDescriptor
	fields := msg.Fields()
	for i := range fields.Len() {
		f := fields.Get(i)
		if f.Message() == nil || f.IsList() || f.IsMap() {
			continue
		}
		if f.Message().FullName() == principalName {
			paths = append(paths, []protoreflect.FieldDescriptor{f})
			continue
		}
		if depth > 1 {
			for _, sub := range principalPaths(f.Message(), depth-1) {
				paths = append(paths, append([]protoreflect.FieldDescriptor{f}, sub...))
			}
		}
	}
	return paths
}

func TestInterceptorCoversEveryMethodWithPrincipal(t *testing.T) {
	covered := 0
	services := svcv1.File_cerbos_svc_v1_svc_proto.Services()
	for i := range services.Len() {
		methods := services.Get(i).Methods()
		for j := range methods.Len() {
			input := methods.Get(j).Input()
			for _, path := range principalPaths(input, 2) {
				name := string(methods.Get(j).Name())
				for _, f := range path[:len(path)-1] {
					name += "/" + string(f.Name())
				}

				t.Run(name, func(t *testing.T) {
					mt, err := protoregistry.GlobalTypes.FindMessageByName(input.FullName())
					if err != nil {
						t.Fatal(err)
					}
					req := mt.New()
					msg := req
					for _, f := range path[:len(path)-1] {
						msg = msg.Mutable(f).Message()
					}
					principal := &enginev1.Principal{Id: "anton"}
					msg.Set(path[len(path)-1], protoreflect.ValueOfMessage(principal.ProtoReflect()))

					var got *enginev1.Principal
					handlerCalled, err := call(func(p *enginev1.Principal) error {
						got = p
						return nil
					}, req.Interface())
					if err != nil || !handlerCalled {
						t.Fatalf("err = %v, handler called = %v", err, handlerCalled)
					}
					if got != principal {
						t.Error("the hook didn't get the request's principal")
					}
				})
				covered++
			}
		}
	}
	// 4 decision APIs, PlaygroundEvaluate and the 4 requests wrapped by PlaygroundProxy.
	if covered != 9 {
		t.Errorf("covered %d requests with a principal, want 9", covered)
	}
}

func TestInterceptorFailsClosed(t *testing.T) {
	req := &requestv1.CheckResourcesRequest{Principal: &enginev1.Principal{Id: "anton"}}
	handlerCalled, err := call(func(*enginev1.Principal) error {
		return errors.New("boom")
	}, req)
	if status.Code(err) != codes.InvalidArgument {
		t.Errorf("code = %v, want InvalidArgument", status.Code(err))
	}
	if handlerCalled {
		t.Error("handler called after the mapping failed")
	}
}

func TestInterceptorPassesOtherRequests(t *testing.T) {
	for _, req := range []any{&requestv1.ServerInfoRequest{}, &requestv1.CheckResourcesRequest{}} {
		handlerCalled, err := call(func(*enginev1.Principal) error {
			t.Fatal("hook called")
			return nil
		}, req)
		if err != nil || !handlerCalled {
			t.Errorf("%T: err = %v, handler called = %v", req, err, handlerCalled)
		}
	}
}

func TestUnaryServerInterceptorConfiguration(t *testing.T) {
	file := t.TempDir() + "/mapping.json"
	if err := os.WriteFile(file, []byte(`{"guardianRoles": {"my_ouadmin": {"cerbosRoles": [{"name": "udm_ouadmin"}]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name    string
		env     map[string]string
		wantErr bool
	}{
		{"off", nil, false},
		{"file", map[string]string{EnvFile: file}, false},
		{"missing file", map[string]string{EnvFile: file + ".missing"}, true},
		{"file and URL", map[string]string{EnvFile: file, EnvURL: "http://localhost:8099/guardian-roles"}, true},
		{"invalid interval", map[string]string{EnvURL: "http://localhost:8099/guardian-roles", EnvInterval: "often"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for _, key := range []string{EnvFile, EnvURL, EnvInterval} {
				t.Setenv(key, tt.env[key])
			}
			if _, err := UnaryServerInterceptor(); (err != nil) != tt.wantErr {
				t.Errorf("err = %v, want error %v", err, tt.wantErr)
			}
		})
	}
}

func TestUnaryServerInterceptorMapsFromFile(t *testing.T) {
	file := t.TempDir() + "/mapping.json"
	if err := os.WriteFile(file, []byte(mappingUDM), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvFile, file)
	t.Setenv(EnvURL, "")
	t.Setenv(EnvInterval, "")
	intercept, err := UnaryServerInterceptor()
	if err != nil {
		t.Fatal(err)
	}

	req := &requestv1.CheckResourcesRequest{Principal: principal(t, nil, []any{"my_ouadmin"})}
	if _, err := intercept(context.Background(), req, &grpc.UnaryServerInfo{}, func(context.Context, any) (any, error) { return nil, nil }); err != nil {
		t.Fatal(err)
	}
	if got := req.GetPrincipal().GetRoles(); !slices.Equal(got, []string{"udm_ouadmin"}) {
		t.Errorf("roles = %v, want [udm_ouadmin]", got)
	}
	if req.GetPrincipal().GetAttr()[AttrMappingVersion].GetStringValue() == "" {
		t.Error("no mapping version in the principal's attributes")
	}
}
