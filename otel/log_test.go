package otel

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/log"
	"go.opentelemetry.io/otel/sdk/resource"
	"go.opentelemetry.io/otel/trace"
	logspb "go.opentelemetry.io/proto/slim/otlp/collector/logs/v1"
	"google.golang.org/protobuf/proto"
)

func TestLogExporter(t *testing.T) {
	ctx := t.Context()
	res := resource.NewSchemaless(attribute.String("gcp.project_id", "test-project"))
	t.Setenv("OTEL_LOGS_EXPORTER", "")
	disabled := newLoggerProvider(ctx, res, "test-project")
	require.False(t, disabled.Logger("test").Enabled(ctx, log.EnabledParameters{}))
	require.NoError(t, disabled.Shutdown(ctx))

	requests := make(chan []byte, 1)
	receiver := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/logs" {
			t.Errorf("unexpected export path %s", r.URL.Path)
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
		}
		requests <- body
		w.Header().Set("Content-Type", "application/x-protobuf")
	}))
	defer receiver.Close()

	t.Setenv("OTEL_LOGS_EXPORTER", "otlp")
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", receiver.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_ENDPOINT", "")
	t.Setenv("OTEL_EXPORTER_OTLP_LOGS_COMPRESSION", "none")
	provider := newLoggerProvider(ctx, res, "test-project")
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID: trace.TraceID{1}, SpanID: trace.SpanID{2}, TraceFlags: trace.FlagsSampled,
	})
	var event log.Record
	event.SetEventName("test.event")
	event.SetBody(attribute.MapValue(attribute.String("key", "value")))
	provider.Logger("test").Emit(trace.ContextWithSpanContext(ctx, sc), event)
	require.NoError(t, provider.Shutdown(ctx))

	require.Len(t, requests, 1)
	var batch logspb.ExportLogsServiceRequest
	require.NoError(t, proto.Unmarshal(<-requests, &batch))
	require.Len(t, batch.GetResourceLogs(), 1)
	logs := batch.GetResourceLogs()[0]
	require.Equal(t, "test-project", logs.GetResource().GetAttributes()[0].GetValue().GetStringValue())
	records := logs.GetScopeLogs()[0].GetLogRecords()
	require.Len(t, records, 1)
	got := records[0]
	require.Equal(t, "test.event", got.GetEventName())
	require.Equal(t, sc.TraceID().String(), trace.TraceID(got.GetTraceId()).String())
	require.Equal(t, sc.SpanID().String(), trace.SpanID(got.GetSpanId()).String())
	require.Equal(t, "value", got.GetBody().GetKvlistValue().GetValues()[0].GetValue().GetStringValue())
}
