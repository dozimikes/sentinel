package reporting

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"time"

	"github.com/survetic/sentinel/internal/command/cases"
)

type Format string

const (
	FormatJSON Format = "json"
	FormatCSV  Format = "csv"
	FormatPDF  Format = "pdf"
)

type ReportSpec struct {
	ID          string
	Title       string
	Format      Format
	PeriodFrom    time.Time
	PeriodTo    time.Time
	CaseIDs     []string
	Zone        string
	SeverityMin cases.Severity
	IncludeUnresolved bool
}

type Generator struct{}

func NewGenerator() *Generator { return &Generator{} }

type ReportRow struct {
	CaseID     string         `json:"case_id"`
	Title      string         `json:"title"`
	Severity   cases.Severity `json:"severity"`
	Status     string         `json:"status"`
	Zone       string         `json:"zone"`
	EvidenceCount int         `json:"evidence_count"`
	CreatedAt  time.Time      `json:"created_at"`
	UpdatedAt  time.Time      `json:"updated_at"`
	AssignedTo string         `json:"assigned_to"`
}

func (g *Generator) Build(ctx context.Context, mgr *cases.Manager, spec ReportSpec, w io.Writer) error {
	cs := mgr.ListBySeverity(ctx, spec.SeverityMin)
	rows := make([]ReportRow, 0, len(cs))
	for _, c := range cs {
		if spec.Zone != "" && c.Zone != spec.Zone {
			continue
		}
		if !spec.PeriodFrom.IsZero() && c.CreatedAt.Before(spec.PeriodFrom) {
			continue
		}
		if !spec.PeriodTo.IsZero() && c.CreatedAt.After(spec.PeriodTo) {
			continue
		}
		rows = append(rows, ReportRow{
			CaseID:        c.ID,
			Title:         c.Title,
			Severity:      c.Severity,
			Status:        c.Status,
			Zone:          c.Zone,
			EvidenceCount: len(c.EvidenceIDs),
			CreatedAt:     c.CreatedAt,
			UpdatedAt:     c.UpdatedAt,
			AssignedTo:    c.AssignedTo,
		})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].CreatedAt.After(rows[j].CreatedAt) })

	switch spec.Format {
	case FormatJSON:
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(map[string]interface{}{
			"report_id":  spec.ID,
			"title":      spec.Title,
			"generated":  time.Now().UTC(),
			"from":       spec.PeriodFrom,
			"to":         spec.PeriodTo,
			"row_count":  len(rows),
			"rows":       rows,
		})
	case FormatCSV:
		cw := csv.NewWriter(w)
		defer cw.Flush()
		cw.Write([]string{"case_id", "title", "severity", "status", "zone", "evidence_count", "created_at", "updated_at", "assigned_to"})
		for _, r := range rows {
			cw.Write([]string{
				r.CaseID, r.Title, string(r.Severity), r.Status, r.Zone,
				fmt.Sprintf("%d", r.EvidenceCount),
				r.CreatedAt.Format(time.RFC3339),
				r.UpdatedAt.Format(time.RFC3339),
				r.AssignedTo,
			})
		}
		return cw.Error()
	default:
		return fmt.Errorf("format %s not implemented", spec.Format)
	}
}
