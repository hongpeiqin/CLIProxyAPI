package configaccess

import (
	"context"
	"net/http"
	"testing"
)

func TestProviderAuthenticateAcceptsQueryAPIKeyAliases(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		wantSource string
	}{
		{name: "api_key", target: "/v1/models?api_key=test-key", wantSource: "query-api-key"},
		{name: "apikey", target: "/v1/models?apikey=test-key", wantSource: "query-apikey"},
		{name: "api-key", target: "/v1/models?api-key=test-key", wantSource: "query-api-key-dashed"},
	}

	provider := newProvider("test", []string{"test-key"})

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req, err := http.NewRequest(http.MethodGet, tt.target, nil)
			if err != nil {
				t.Fatal(err)
			}

			result, authErr := provider.Authenticate(context.Background(), req)
			if authErr != nil {
				t.Fatalf("unexpected auth error: %v", authErr)
			}
			if result == nil {
				t.Fatal("expected auth result")
			}
			if result.Principal != "test-key" {
				t.Fatalf("expected principal test-key, got %q", result.Principal)
			}
			if result.Metadata["source"] != tt.wantSource {
				t.Fatalf("expected source %q, got %q", tt.wantSource, result.Metadata["source"])
			}
		})
	}
}
