// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter // import "github.com/infosys-otel/otel-collector-mongodbexporter"

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.opentelemetry.io/collector/pdata/ptrace"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/model"
)

type tracesExporter struct {
	exp *mongodbExporter
}

func (e *tracesExporter) pushTracesData(ctx context.Context, td ptrace.Traces) error {
	docs := model.TracesToDocuments(td)
	if len(docs) == 0 {
		return nil
	}

	ifaces := make([]any, len(docs))
	for i, d := range docs {
		ifaces[i] = d
	}

	opts := options.InsertMany().SetOrdered(false)
	_, err := e.exp.tracesColl.InsertMany(ctx, ifaces, opts)
	return handleInsertError(err)
}
