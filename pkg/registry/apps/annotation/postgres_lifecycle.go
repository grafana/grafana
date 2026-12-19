package annotation

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
)

// Cleanup drops partitions past the retention TTL, then trims namespaces over their per-tenant limits.
func (s *PostgreSQLStore) Cleanup(ctx context.Context) (int64, error) {
	dropped, err := s.dropExpiredPartitions(ctx)
	if err != nil {
		return dropped, err
	}
	trimmed, err := s.enforceCountLimits(ctx)
	return dropped + trimmed, err
}

// enforceCountLimits trims namespaces that exceed their per-tenant annotation count limits.
// It returns the number of rows deleted and any error encountered.
func (s *PostgreSQLStore) enforceCountLimits(ctx context.Context) (int64, error) {
	if !s.config.CountLimitsEnabled {
		return 0, nil
	}
	if s.config.Retention == nil {
		s.logger.Warn("Annotation count limits are enabled but no retention settings provider is configured, so they will not run")
		return 0, nil
	}

	counts, err := s.namespaceCounts(ctx)
	if err != nil {
		return 0, err
	}

	dryRun := s.config.CountLimitsDryRun
	var overLimitNamespaces, lookupErrors int
	var overLimitRows, deleted int64
	for namespace, count := range counts {
		settings, err := s.config.Retention.GetRetentionSettings(ctx, namespace)
		if err != nil {
			lookupErrors++
			s.logger.Warn("Skipping annotation count limit", "namespace", namespace, "err", err)
			continue
		}
		limit := settings.MaxCount()
		if limit <= 0 || count <= limit {
			continue
		}

		rows, err := s.trimNamespace(ctx, namespace, limit, dryRun)
		if !dryRun {
			deleted += rows
		}
		if err != nil {
			return deleted, fmt.Errorf("trim namespace %s to %d annotations: %w", namespace, limit, err)
		}
		overLimitNamespaces++
		overLimitRows += rows
		s.logger.Info("Annotation namespace over its count limit", "namespace", namespace, "rows", count, "limit", limit, "over_limit_rows", rows, "dry_run", dryRun)
	}

	s.logger.Info("Checked annotation count limits", "namespaces", len(counts), "over_limit_namespaces", overLimitNamespaces,
		"over_limit_rows", overLimitRows, "deleted", deleted, "lookup_errors", lookupErrors, "dry_run", dryRun)
	return deleted, nil
}

// trimNamespace deletes rows in the specified namespace that exceed the given limit.
// If dryRun is true, it only counts the rows that would be deleted without actually deleting them.
func (s *PostgreSQLStore) trimNamespace(ctx context.Context, namespace string, limit int64, dryRun bool) (int64, error) {
	// Determine the cutoff time_end for rows that exceed the limit
	var cutoff int64
	err := s.pool.QueryRow(ctx, `
		SELECT time_end FROM annotations
		WHERE namespace = $1 AND deleted_at IS NULL
		ORDER BY time_end DESC
		OFFSET $2 LIMIT 1`,
		namespace, limit-1).Scan(&cutoff)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}

	if dryRun {
		var rows int64
		err := s.pool.QueryRow(ctx, `
			SELECT count(*) FROM annotations
			WHERE namespace = $1 AND time_end < $2`,
			namespace, cutoff).Scan(&rows)
		return rows, err
	}

	// Delete rows in batches until there are no more rows exceeding the limit
	var deleted int64
	for {
		tag, err := s.pool.Exec(ctx, `
			DELETE FROM annotations
			WHERE namespace = $1 AND (name, time_end) IN (
				SELECT name, time_end FROM annotations
				WHERE namespace = $1 AND time_end < $2
				LIMIT $3)`,
			namespace, cutoff, s.config.CountLimitBatchSize)
		if err != nil {
			return deleted, err
		}
		deleted += tag.RowsAffected()
		if tag.RowsAffected() < s.config.CountLimitBatchSize {
			return deleted, nil
		}
	}
}

func (s *PostgreSQLStore) namespaceCounts(ctx context.Context) (map[string]int64, error) {
	rows, err := s.pool.Query(ctx, "SELECT namespace, count(*) FROM annotations WHERE deleted_at IS NULL GROUP BY namespace")
	if err != nil {
		return nil, fmt.Errorf("count annotations per namespace: %w", err)
	}
	counts := map[string]int64{}
	var namespace string
	var count int64
	if _, err := pgx.ForEachRow(rows, []any{&namespace, &count}, func() error {
		counts[namespace] = count
		return nil
	}); err != nil {
		return nil, fmt.Errorf("count annotations per namespace: %w", err)
	}
	return counts, nil
}

func (s *PostgreSQLStore) dropExpiredPartitions(ctx context.Context) (int64, error) {
	if s.config.RetentionTTL <= 0 {
		return 0, nil
	}
	now := time.Now().UTC()
	cutoffPartition := getPartitionName(now.Add(-s.config.RetentionTTL).UnixMilli())
	// Don't drop partitions less than 24 hours old even if they're past TTL
	minKeepPartition := getPartitionName(now.Add(-24 * time.Hour).UnixMilli())

	// Get all existing partitions
	partitions, err := listPartitions(ctx, s.pool)
	if err != nil {
		return 0, fmt.Errorf("failed to list partitions: %w", err)
	}

	var totalDeleted int64

	// Iterate through partitions and drop those older than cutoff
	for _, partition := range partitions {
		if partition.Name >= cutoffPartition || partition.Name >= minKeepPartition {
			continue
		}

		partitionIdent := pgx.Identifier{partition.Name}.Sanitize()

		// Count rows to be deleted
		var count int64
		countQuery := fmt.Sprintf("SELECT COUNT(*) FROM %s", partitionIdent)
		if err := s.pool.QueryRow(ctx, countQuery).Scan(&count); err != nil {
			// Log error but continue with other partitions since this is just for metrics
			s.logger.Warn("Failed to count rows in partition", "partition", partition.Name, "err", err)
			count = 0
		}

		// Detach partition first to avoid locking the main table during deletion
		detachQuery := fmt.Sprintf("ALTER TABLE annotations DETACH PARTITION %s", partitionIdent)
		if _, err := s.pool.Exec(ctx, detachQuery); err != nil {
			return totalDeleted, fmt.Errorf("failed to detach partition %s: %w", partition.Name, err)
		}

		// Drop the detached partition
		dropQuery := fmt.Sprintf("DROP TABLE %s", partitionIdent)
		if _, err := s.pool.Exec(ctx, dropQuery); err != nil {
			return totalDeleted, fmt.Errorf("failed to drop partition %s: %w", partition.Name, err)
		}

		totalDeleted += count
	}

	return totalDeleted, nil
}
