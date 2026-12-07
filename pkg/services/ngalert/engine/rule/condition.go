package rule

import (
	"maps"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
)

// Condition is what the evaluator runs for a rule.
type Condition struct {
	// RefID is the query or expression whose result is evaluated.
	RefID string
	// Queries are the rule's queries and expressions.
	Queries []models.AlertQuery
	// Metadata is sent with the evaluation request as X-Rule-{Key} headers.
	Metadata map[string]string
}

// WithFolder returns a copy of c with the folder title in its metadata.
func (c Condition) WithFolder(folderTitle string) Condition {
	return c.withMetadata("Folder", folderTitle)
}

// WithSource returns a copy of c with the evaluation source (such as "scheduler") in its metadata.
func (c Condition) WithSource(source string) Condition {
	return c.withMetadata("Source", source)
}

func (c Condition) withMetadata(key, value string) Condition {
	meta := make(map[string]string, len(c.Metadata)+1)
	maps.Copy(meta, c.Metadata)
	meta[key] = value
	c.Metadata = meta
	return c
}

// ToModel converts c for evaluators that take models.Condition. The result shares c's queries and metadata.
func (c Condition) ToModel() models.Condition {
	return models.Condition{
		Metadata:  c.Metadata,
		Condition: c.RefID,
		Data:      c.Queries,
	}
}
