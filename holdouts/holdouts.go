// Package holdouts reads the CNCF foundation's project-maintainers.csv, which
// lists the projects that have not adopted a .project repo and still keep their
// registered maintainers there.
package holdouts

import (
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// Repo and Path locate the file in github.com/cncf/foundation.
	Owner = "cncf"
	Repo  = "foundation"
	Path  = "project-maintainers.csv"
	Ref   = "main"
)

// Parse returns the project labels in the CSV. A row that has a maturity in
// its first column starts a project; rows whose maturity is blank are further
// teams of the project above them (for example "Kubernetes maintainers" and a
// second steering team), so they add no label of their own.
func Parse(r io.Reader) ([]string, error) {
	reader := csv.NewReader(r)
	reader.FieldsPerRecord = -1
	rows, err := reader.ReadAll()
	if err != nil {
		return nil, fmt.Errorf("read project-maintainers.csv: %w", err)
	}
	if len(rows) == 0 {
		return nil, errors.New("project-maintainers.csv is empty")
	}
	header := rows[0]
	if len(header) < 2 || !strings.EqualFold(strings.TrimSpace(header[1]), "Project") {
		return nil, errors.New("project-maintainers.csv: second column is not \"Project\"")
	}
	var projects []string
	for _, row := range rows[1:] {
		if len(row) < 2 {
			continue
		}
		maturity := strings.TrimSpace(row[0])
		label := strings.TrimSpace(row[1])
		if maturity == "" || label == "" {
			continue
		}
		projects = append(projects, label)
	}
	if len(projects) == 0 {
		return nil, errors.New("project-maintainers.csv lists no projects")
	}
	return projects, nil
}

// Matches reports whether a maintainer-d project is one of the listed projects.
// Names compare ignoring case and spacing; a project also matches when the CSV
// label is its name followed by a team, so "Kubernetes" matches the label
// "Kubernetes steering".
func Matches(labels []string, projectName string) bool {
	name := normalize(projectName)
	if name == "" {
		return false
	}
	for _, label := range labels {
		l := normalize(label)
		if l == name || strings.HasPrefix(l, name+" ") {
			return true
		}
	}
	return false
}

func normalize(s string) string {
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}
