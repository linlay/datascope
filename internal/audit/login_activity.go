package audit

import (
	"context"
	"errors"
	"time"
)

// LoginActivity counts completed platform authentications in half-open time buckets.
type LoginActivity struct {
	Users           int    `json:"users"`
	Success         int    `json:"success"`
	Failed          int    `json:"failed"`
	Trend           []int  `json:"trend"`
	OIDCFailures    int    `json:"oidc_failures"`
	LastOIDCFailure string `json:"last_oidc_failure"`
}

func (s *Store) LoginActivity(ctx context.Context, start, end time.Time, width time.Duration, buckets int) (LoginActivity, error) {
	a := LoginActivity{Trend: make([]int, buckets)}
	if s == nil || s.db == nil {
		return a, errors.New("审计存储不可用")
	}
	s.Flush(ctx)
	from, to := start.UTC().Format("2006-01-02T15:04:05"), end.UTC().Format("2006-01-02T15:04:05")
	// Include the whole starting second, including fractional UTC timestamps.

	const filter = " FROM AUDIT_EVENT WHERE KIND_='auth.login' AND STARTED_AT_>=? AND STARTED_AT_<? AND json_extract(DATA_,'$.status') IN ('success','failed')"
	err := s.db.QueryRowContext(ctx, "SELECT COUNT(DISTINCT CASE WHEN json_extract(DATA_,'$.status')='success' THEN NULLIF(json_extract(DATA_,'$.actor_id'),0) END)"+filter, from, to).Scan(&a.Users)
	if err != nil {
		return a, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT (unixepoch(substr(STARTED_AT_,1,19))-?)/?,json_extract(DATA_,'$.status'),COUNT(*)"+filter+" GROUP BY 1,2", start.Unix(), int64(width/time.Second), from, to)
	if err != nil {
		return a, err
	}
	defer rows.Close()
	for rows.Next() {
		var i, n int
		var status string
		if err := rows.Scan(&i, &status, &n); err != nil {
			return a, err
		}
		if i >= 0 && i < buckets {
			a.Trend[i] += n
		}
		if status == "success" {
			a.Success += n
		} else {
			a.Failed += n
		}
	}
	if err := rows.Err(); err != nil {
		return a, err
	}
	rows.Close()
	// Count failures since the most recent successful OIDC callback in the last 15 minutes.
	err = s.db.QueryRowContext(ctx, `WITH callbacks AS (
 SELECT STARTED_AT_,json_extract(DATA_,'$.status') AS status FROM AUDIT_EVENT
 WHERE KIND_='auth.login' AND STARTED_AT_>=? AND STARTED_AT_<? AND json_extract(DATA_,'$.tool')='oidc')
 SELECT COUNT(*),COALESCE(MAX(STARTED_AT_),'') FROM callbacks WHERE status='failed'
 AND STARTED_AT_>COALESCE((SELECT MAX(STARTED_AT_) FROM callbacks WHERE status='success'),'')`,
		end.Add(-15*time.Minute).UTC().Format("2006-01-02T15:04:05"), to).Scan(&a.OIDCFailures, &a.LastOIDCFailure)
	return a, err
}
