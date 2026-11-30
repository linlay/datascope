package application

import (
	"context"
	"datascope-server/internal/audit"
	"datascope-server/internal/management"
	"errors"
	"time"
)

type dashboardIssue struct {
	Kind         string                      `json:"kind"`
	Organization *management.Organization    `json:"organization,omitempty"`
	Source       *management.DirectorySource `json:"source,omitempty"`
	Last         string                      `json:"last,omitempty"`
	Count        int                         `json:"count,omitempty"`
	Bytes        int64                       `json:"bytes,omitempty"`
}

func (s *Service) platformDashboard(ctx context.Context, actor management.User, hours int) (any, error) {
	if hours == 0 {
		hours = 24
	}
	if hours != 24 && hours != 168 {
		return nil, errors.New("不支持的统计窗口")
	}
	end := time.Now().UTC().Truncate(time.Second)
	width := time.Hour
	buckets := 24
	if hours == 168 {
		width = 24 * time.Hour
		buckets = 7
	}
	start := end.Add(-time.Duration(hours) * time.Hour)
	directory, err := s.Management.PlatformDirectory(ctx, actor)
	if err != nil {
		return nil, err
	}
	var activity *audit.LoginActivity
	observed, auditErr := s.Management.Audit.LoginActivity(ctx, start, end, width, buckets)
	if auditErr == nil {
		activity = &observed
	}
	max, capacity, err := management.RegistrationLimits("DATASCOPE_ORG_SOURCE_LIMIT", 100)
	if err != nil {
		return nil, err
	}
	users, err := s.Management.Users(ctx)
	if err != nil {
		return nil, err
	}
	disabled := map[int64]bool{}
	for _, u := range users {
		disabled[u.ID] = !u.Active
	}
	rows, err := s.Management.DB.QueryContext(ctx, "SELECT ORG_,SUM(BYTES_) FROM ORG_REGISTRATION GROUP BY ORG_")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	stored := map[string]int64{}
	for rows.Next() {
		var id string
		var n int64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		stored[id] = n
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	checks := s.Catalog.CheckSummaries()
	counts := map[string]int{}
	issues := []dashboardIssue{}
	var success, failed, personal int
	for _, src := range directory.Sources {
		counts[src.Organization]++
		c, ok := checks[src.ID]
		if !ok {
			continue
		}
		if c.Failures == 0 {
			success++
			continue
		}
		failed++
		if c.Failures >= 2 {
			issues = append(issues, dashboardIssue{Kind: "source", Source: &src, Count: c.Failures, Last: c.Attempted.Format(time.RFC3339)})
		}
	}
	if activity != nil && activity.OIDCFailures >= 5 {
		issues = append(issues, dashboardIssue{Kind: "oidc", Count: activity.OIDCFailures, Last: activity.LastOIDCFailure})
	}
	for _, org := range directory.Organizations {
		if org.Personal {
			personal++
		} else if disabled[org.Owner] {
			issues = append(issues, dashboardIssue{Kind: "owner", Organization: &org})
		}
		if counts[org.ID] >= max || stored[org.ID] >= capacity {
			issues = append(issues, dashboardIssue{Kind: "quota", Organization: &org, Count: counts[org.ID], Bytes: stored[org.ID]})
		}
	}
	return map[string]any{"as_of": end, "start": start, "teams": len(directory.Organizations) - personal, "personal": personal, "sources": len(directory.Sources), "checked": success, "failed": failed, "activity": activity, "issues": issues, "source_limit": max, "byte_limit": capacity}, nil
}
