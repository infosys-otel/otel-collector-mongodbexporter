// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter // import "github.com/infosys-otel/otel-collector-mongodbexporter"

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.opentelemetry.io/collector/pdata/plog"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/model"
)

type logsExporter struct {
	exp *mongodbExporter
}

func (e *logsExporter) pushLogsData(ctx context.Context, ld plog.Logs) error {
	docs := model.LogsToDocuments(ld)
	if len(docs) == 0 {
		return nil
	}

	ifaces := make([]any, len(docs))
	for i, d := range docs {
		ifaces[i] = d
	}

	opts := options.InsertMany().SetOrdered(false)
	_, err := e.exp.logsColl.InsertMany(ctx, ifaces, opts)
	return handleInsertError(err)
}
