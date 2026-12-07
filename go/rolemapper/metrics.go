// SPDX-FileCopyrightText: 2026 Univention GmbH
// SPDX-License-Identifier: AGPL-3.0-only

package rolemapper

import (
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/metric"
)

// Cerbos exports every instrument of the global meter provider on /_cerbos/metrics, these included.
// An instrument that fails to register is a no-op, so the errors are ignored.
var meter = otel.Meter("univention.de/guardian/rolemapper")

var (
	rejectedRequests, _ = meter.Int64Counter(
		"guardian_rolemapper_rejected_requests",
		metric.WithDescription("Requests rejected because their principal couldn't be mapped"),
	)
	sourceErrors, _ = meter.Int64Counter(
		"guardian_rolemapper_source_errors",
		metric.WithDescription("Failed reads of the mapping source"),
	)
	lastSuccessfulRead, _ = meter.Int64Gauge(
		"guardian_rolemapper_last_successful_read",
		metric.WithDescription("Unix time of the last successful read of the mapping source, whether the mapping changed or not"),
		metric.WithUnit("s"),
	)
)
