package server

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"

	"github.com/curioswitch/go-curiostack/config"
)

func TestMainTelemetryProject(t *testing.T) {
	t.Setenv("GOOGLE_PROJECT", "test-project")
	t.Setenv("OTEL_METRICS_EXPORTER", "none")
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	t.Setenv("OTEL_TRACES_SAMPLER", "always_on")

	var project string
	Main(&config.Common{}, nil, func(ctx context.Context, _ *config.Common, _ *Server) error {
		// Metrics and traces share the same resource.
		_, span := otel.Tracer("test").Start(ctx, "startup")
		defer span.End()
		recorded, ok := span.(sdktrace.ReadOnlySpan)
		require.True(t, ok)
		id, _ := recorded.Resource().Set().Value("gcp.project_id")
		project = id.AsString()
		return context.Canceled // Stop before starting the HTTP server.
	})
	require.Equal(t, "test-project", project)
}
