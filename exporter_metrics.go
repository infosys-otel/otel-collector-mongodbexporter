// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package mongodbexporter // import "github.com/infosys-otel/otel-collector-mongodbexporter"

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.opentelemetry.io/collector/pdata/pmetric"

	"github.com/infosys-otel/otel-collector-mongodbexporter/internal/model"
)

type metricsExporter struct {
	exp *mongodbExporter
}

func (e *metricsExporter) pushMetricsData(ctx context.Context, md pmetric.Metrics) error {
	docsByType := model.MetricsToDocuments(md)

	var errs []error
	for metricType, docs := range docsByType {
		if len(docs) == 0 {
			continue
		}

		coll, ok := e.exp.metricColls[metricType]
		if !ok {
			e.exp.logger.Sugar().Warnf("no collection configured for metric type %q, skipping %d documents", metricType, len(docs))
			continue
		}

		ifaces := make([]any, len(docs))
		for i, d := range docs {
			ifaces[i] = d
		}

		opts := options.InsertMany().SetOrdered(false)
		_, err := coll.InsertMany(ctx, ifaces, opts)
		err = handleInsertError(err)
		if err != nil {
			errs = append(errs, fmt.Errorf("metric type %q: %w", metricType, err))
		}
	}

	if len(errs) > 0 {
		return fmt.Errorf("errors inserting metrics: %v", errs)
	}
	return nil
}
