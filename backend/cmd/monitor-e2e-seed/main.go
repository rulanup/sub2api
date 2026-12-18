// Command monitor-e2e-seed creates and removes test-owned Channel Monitor V2
// data for the Playwright acceptance suite. It is intentionally explicit:
// it refuses to run unless E2E_ALLOW_DB_SEED=1 and E2E_DB_DSN are set, and it
// only deletes groups whose names start with the e2e-monitor- prefix.
package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/Wei-Shaw/sub2api/internal/repository"
	"github.com/lib/pq"
)

const groupPrefix = "e2e-monitor-"

type seedSlot struct {
	RangeKey string
	State    string
	Age      time.Duration
	OK       int
	Errs     int
}

type seededGroup struct {
	ID             int64                        `json:"id"`
	Name           string                       `json:"name"`
	Platform       string                       `json:"platform"`
	RateMultiplier float64                      `json:"rate_multiplier"`
	Buckets        map[string]map[string]string `json:"buckets"`
}

type seedManifest struct {
	RunID  string        `json:"run_id"`
	Prefix string        `json:"prefix"`
	Groups []seededGroup `json:"groups"`
}

type groupSpec struct {
	Name           string
	Platform       string
	RateMultiplier float64
}

func main() {
	if len(os.Args) < 2 {
		fatal("usage: monitor-e2e-seed <seed|cleanup> [flags]")
	}
	switch os.Args[1] {
	case "seed":
		runSeed(os.Args[2:])
	case "cleanup":
		runCleanup(os.Args[2:])
	default:
		fatal("unknown command %q", os.Args[1])
	}
}

func requireSafety() (string, error) {
	if os.Getenv("E2E_ALLOW_DB_SEED") != "1" {
		return "", errors.New("refusing to modify the database: set E2E_ALLOW_DB_SEED=1")
	}
	dsn := strings.TrimSpace(os.Getenv("E2E_DB_DSN"))
	if dsn == "" {
		return "", errors.New("E2E_DB_DSN is required")
	}
	return dsn, nil
}

func runSeed(args []string) {
	fs := flag.NewFlagSet("seed", flag.ExitOnError)
	runID := fs.String("run-id", "", "unique run identifier (default: timestamp)")
	_ = fs.Parse(args)
	if *runID == "" {
		*runID = fmt.Sprintf("%d", time.Now().UnixNano())
	}
	dsn, err := requireSafety()
	if err != nil {
		fatal("%v", err)
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		fatal("open db: %v", err)
	}
	defer db.Close()
	if err := db.PingContext(ctx); err != nil {
		fatal("ping db: %v", err)
	}

	prefix := groupPrefix + *runID
	// A retry of the same run must not duplicate groups.
	if err := cleanupPrefix(ctx, db, prefix); err != nil {
		fatal("cleanup existing run: %v", err)
	}
	// Remove stale groups from crashed runs; only the test-owned prefix is touched.
	if err := cleanupStale(ctx, db, 30*time.Minute); err != nil {
		fatal("cleanup stale test groups: %v", err)
	}

	var userID, apiKeyID, accountID int64
	if err := db.QueryRowContext(ctx, "SELECT id FROM users ORDER BY id LIMIT 1").Scan(&userID); err != nil {
		fatal("select a user: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT id FROM api_keys ORDER BY id LIMIT 1").Scan(&apiKeyID); err != nil {
		fatal("select an api key: %v", err)
	}
	if err := db.QueryRowContext(ctx, "SELECT id FROM accounts ORDER BY id LIMIT 1").Scan(&accountID); err != nil {
		fatal("select an account: %v", err)
	}

	now := time.Now().UTC().Truncate(time.Minute)
	specs := []groupSpec{
		{Name: prefix + "-openai", Platform: "openai", RateMultiplier: 1.5},
		{Name: prefix + "-gemini", Platform: "gemini", RateMultiplier: 2.0},
	}
	slots := []seedSlot{
		// 90m: one-minute buckets cover every sample/health state.
		{RangeKey: "90m", State: "healthy", Age: 70 * time.Minute, OK: 60},
		{RangeKey: "90m", State: "degraded", Age: 60 * time.Minute, OK: 50, Errs: 6},
		{RangeKey: "90m", State: "critical", Age: 50 * time.Minute, OK: 100, Errs: 50},
		{RangeKey: "90m", State: "insufficient_success", Age: 40 * time.Minute, OK: 1},
		{RangeKey: "90m", State: "insufficient_failure", Age: 35 * time.Minute, Errs: 1},
		{RangeKey: "90m", State: "insufficient_49", Age: 30 * time.Minute, OK: 49},
		{RangeKey: "90m", State: "healthy_recent", Age: 20 * time.Minute, OK: 60},
		// 24h: 15m display buckets.
		{RangeKey: "24h", State: "healthy", Age: 12 * time.Hour, OK: 60},
		{RangeKey: "24h", State: "degraded", Age: 10 * time.Hour, OK: 50, Errs: 6},
		{RangeKey: "24h", State: "critical", Age: 8 * time.Hour, OK: 100, Errs: 50},
		{RangeKey: "24h", State: "insufficient_success", Age: 6 * time.Hour, OK: 1},
		// 7d: 2h display buckets.
		{RangeKey: "7d", State: "healthy", Age: 3 * 24 * time.Hour, OK: 60},
		{RangeKey: "7d", State: "degraded", Age: 4 * 24 * time.Hour, OK: 50, Errs: 6},
		{RangeKey: "7d", State: "critical", Age: 5 * 24 * time.Hour, OK: 100, Errs: 50},
		{RangeKey: "7d", State: "insufficient_success", Age: 6 * 24 * time.Hour, OK: 1},
		// 30d: 8h display buckets.
		{RangeKey: "30d", State: "healthy", Age: 10 * 24 * time.Hour, OK: 60},
		{RangeKey: "30d", State: "degraded", Age: 15 * 24 * time.Hour, OK: 50, Errs: 6},
		{RangeKey: "30d", State: "critical", Age: 20 * 24 * time.Hour, OK: 100, Errs: 50},
		{RangeKey: "30d", State: "insufficient_success", Age: 25 * 24 * time.Hour, OK: 1},
	}
	targetBucket := map[string]time.Duration{
		"90m": time.Minute,
		"24h": 15 * time.Minute,
		"7d":  2 * time.Hour,
		"30d": 8 * time.Hour,
	}
	noTrafficAges := map[string]time.Duration{
		"90m": 80 * time.Minute,
		"24h": 18 * time.Hour,
		"7d":  2 * 24 * time.Hour,
		// 12d avoids overlapping the 7d critical slot at 5d in the 30d view.
		"30d": 12 * 24 * time.Hour,
	}

	manifest := seedManifest{RunID: *runID, Prefix: prefix}
	for gi, spec := range specs {
		var groupID int64
		if err := db.QueryRowContext(ctx, `
			INSERT INTO groups (name, platform, rate_multiplier, status, is_exclusive, is_private)
			VALUES ($1, $2, $3, 'active', false, false) RETURNING id`,
			spec.Name, spec.Platform, spec.RateMultiplier).Scan(&groupID); err != nil {
			fatal("insert group %s: %v", spec.Name, err)
		}
		seeded := seededGroup{
			ID: groupID, Name: spec.Name, Platform: spec.Platform,
			RateMultiplier: spec.RateMultiplier,
			Buckets:        map[string]map[string]string{},
		}
		model := "gpt-5"
		if spec.Platform == "gemini" {
			model = "gemini-2.5-pro"
		}
		for ri, slot := range slots {
			ts := now.Add(-slot.Age).Truncate(targetBucket[slot.RangeKey])
			seedSlotRows(ctx, db, userID, apiKeyID, accountID, groupID, spec.Platform, model, fmt.Sprintf("%s-%d-%d-%s", prefix, gi, ri, slot.State), ts, slot.OK, slot.Errs)
			if seeded.Buckets[slot.RangeKey] == nil {
				seeded.Buckets[slot.RangeKey] = map[string]string{}
			}
			if _, exists := seeded.Buckets[slot.RangeKey][slot.State]; !exists {
				seeded.Buckets[slot.RangeKey][slot.State] = ts.UTC().Format(time.RFC3339)
			}
		}
		for rangeKey, age := range noTrafficAges {
			ts := now.Add(-age).Truncate(targetBucket[rangeKey])
			if seeded.Buckets[rangeKey] == nil {
				seeded.Buckets[rangeKey] = map[string]string{}
			}
			seeded.Buckets[rangeKey]["no_traffic"] = ts.UTC().Format(time.RFC3339)
		}
		manifest.Groups = append(manifest.Groups, seeded)
	}

	repo := repository.NewChannelMonitorV2Repository(db)
	if err := repo.RecomputeRange(ctx, now.Add(-30*24*time.Hour), now); err != nil {
		fatal("recompute monitor range: %v", err)
	}

	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(manifest); err != nil {
		fatal("encode manifest: %v", err)
	}
}

func runCleanup(args []string) {
	fs := flag.NewFlagSet("cleanup", flag.ExitOnError)
	prefix := fs.String("prefix", groupPrefix, "test group name prefix")
	_ = fs.Parse(args)
	if !strings.HasPrefix(*prefix, groupPrefix) {
		fatal("refusing to delete groups outside the %s prefix", groupPrefix)
	}
	dsn, err := requireSafety()
	if err != nil {
		fatal("%v", err)
	}
	ctx := context.Background()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		fatal("open db: %v", err)
	}
	defer db.Close()
	if err := cleanupPrefix(ctx, db, *prefix); err != nil {
		fatal("cleanup: %v", err)
	}
	fmt.Printf("cleaned %s*\n", *prefix)
}

func cleanupStale(ctx context.Context, db *sql.DB, olderThan time.Duration) error {
	cutoff := time.Now().UTC().Add(-olderThan)
	rows, err := db.QueryContext(ctx, "SELECT name FROM groups WHERE name LIKE $1 AND created_at < $2", groupPrefix+"%", cutoff)
	if err != nil {
		return err
	}
	defer rows.Close()
	var prefixes []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return err
		}
		prefixes = append(prefixes, name)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, name := range prefixes {
		if err := cleanupPrefix(ctx, db, name); err != nil {
			return err
		}
	}
	return nil
}

func cleanupPrefix(ctx context.Context, db *sql.DB, prefix string) error {
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, "SELECT id FROM groups WHERE name LIKE $1", prefix+"%")
	if err != nil {
		return err
	}
	var ids []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return err
	}
	_ = rows.Close()
	if len(ids) == 0 {
		return tx.Commit()
	}
	for _, table := range []string{
		"channel_monitor_v2_metrics_rollup",
		"channel_monitor_v2_user_metrics_rollup",
		"channel_monitor_v2_error_metrics_rollup",
		"channel_monitor_v2_latency_histograms_rollup",
		"channel_monitor_v2_metrics_1m",
		"channel_monitor_v2_user_metrics_1m",
		"channel_monitor_v2_error_metrics_1m",
		"channel_monitor_v2_latency_histograms_1m",
	} {
		if _, err := tx.ExecContext(ctx, fmt.Sprintf("DELETE FROM %s WHERE group_id = ANY($1)", table), pq.Array(ids)); err != nil {
			return fmt.Errorf("clean %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM usage_logs WHERE group_id = ANY($1) OR request_id LIKE $2", pq.Array(ids), prefix+"%"); err != nil {
		return fmt.Errorf("clean usage_logs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM ops_error_logs WHERE group_id = ANY($1) OR request_id LIKE $2", pq.Array(ids), prefix+"%"); err != nil {
		return fmt.Errorf("clean ops_error_logs: %w", err)
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM groups WHERE id = ANY($1)", pq.Array(ids)); err != nil {
		return fmt.Errorf("clean groups: %w", err)
	}
	return tx.Commit()
}

func seedSlotRows(ctx context.Context, db *sql.DB, userID, apiKeyID, accountID, groupID int64, platform, model, prefix string, ts time.Time, ok, errs int) {
	for i := 0; i < ok; i++ {
		_, err := db.ExecContext(ctx, `
			INSERT INTO usage_logs (
				user_id, api_key_id, account_id, request_id, model,
				input_tokens, output_tokens, cache_creation_tokens, cache_read_tokens,
				actual_cost, stream, duration_ms, first_token_ms, created_at,
				group_id, rate_multiplier, request_type, requested_model
			) VALUES ($1,$2,$3,$4,$5,100,200,0,900,0.001,true,3000,1200,$6,$7,1.0,0,$5)`,
			userID, apiKeyID, accountID, fmt.Sprintf("%s-ok-%d", prefix, i), model, ts, groupID)
		if err != nil {
			fatal("insert usage log: %v", err)
		}
	}
	for i := 0; i < errs; i++ {
		_, err := db.ExecContext(ctx, `
			INSERT INTO ops_error_logs (
				request_id, user_id, api_key_id, account_id, group_id, platform, model,
				stream, error_phase, error_type, severity, status_code, error_message,
				error_source, error_owner, upstream_status_code, upstream_error_message,
				created_at, is_count_tokens, request_type
			) VALUES ($1,$2,$3,$4,$5,$6,$7,true,'upstream','upstream_error','P2',500,
				'e2e upstream failure','upstream','provider',500,'e2e upstream failure',$8,false,0)`,
			fmt.Sprintf("%s-err-%d", prefix, i), userID, apiKeyID, accountID, groupID, platform, model, ts)
		if err != nil {
			fatal("insert error log: %v", err)
		}
	}
}

func fatal(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "monitor-e2e-seed: "+format+"\n", args...)
	os.Exit(1)
}
