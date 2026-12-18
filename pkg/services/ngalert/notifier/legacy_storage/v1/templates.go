package v1

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"hash/fnv"
	"math/big"
	"regexp"
	"strings"
	"text/template/parse"
	"unsafe"

	"github.com/grafana/alerting/definition"
	"github.com/grafana/alerting/notify"
	k8svalidation "k8s.io/apimachinery/pkg/util/validation"

	"github.com/grafana/grafana/pkg/services/ngalert/models"
	"github.com/grafana/grafana/pkg/services/ngalert/notifier/legacy_storage/v1/store"
	"github.com/grafana/grafana/pkg/services/sqlstore/migrations/ualert"
)

type TemplateGroup struct {
	ResourceMetadata

	Title   string
	Content string
	Kind    TemplateKind
}

func (t *TemplateGroup) ResourceType() string {
	return "template"
}

func (t *TemplateGroup) ResourceID() string {
	return t.Title
}

type TemplateKind string

const (
	TemplateKindGrafana TemplateKind = "grafana"
	TemplateKindMimir   TemplateKind = "mimir"
)

func (t *TemplateGroup) Validate() error {
	if t.Title == "" {
		return fmt.Errorf("template must have a name")
	}
	if t.Content == "" {
		return fmt.Errorf("template must have content")
	}

	content := strings.TrimSpace(t.Content)
	found, err := regexp.MatchString(`\{\{\s*define`, content)
	if err != nil {
		return fmt.Errorf("failed to match regex: %w", err)
	}
	if !found {
		lines := strings.Split(content, "\n")
		for i, s := range lines {
			lines[i] = "  " + s
		}
		content = strings.Join(lines, "\n")
		content = fmt.Sprintf("{{ define \"%s\" }}\n%s\n{{ end }}", t.Title, content)
	}
	t.Content = content
	if t.Kind == "" {
		t.Kind = TemplateKindGrafana
	}
	postable := definition.PostableApiTemplate{
		Name:    t.Title,
		Content: t.Content,
		Kind:    definition.TemplateKind(t.Kind),
	}
	if err := postable.Validate(); err != nil {
		return err
	}
	def := notify.PostableAPITemplateToTemplateDefinition(postable)
	return def.Validate()
}

// ValidateExternalURLJoin rejects templates that append a path starting with '/' to ExternalURL,
// which always ends with '/' and would produce a double slash. Only applies to Grafana templates.
func (t *TemplateGroup) ValidateExternalURLJoin() error {
	if t.Kind == TemplateKindMimir || !hasExternalURLJoin(t.Content) {
		return nil
	}
	return fmt.Errorf("template %q appends a path starting with '/' to ExternalURL, which already ends with '/' and results in a double slash; remove the leading '/', for example {{ .ExternalURL }}alerting/list", t.Title)
}

// hasExternalURLJoin reports whether the template prints the root ExternalURL field, as .ExternalURL or
// $.ExternalURL, directly followed by text starting with '/'. Other fields named ExternalURL, such as
// labels, are user data and are not matched.
func hasExternalURLJoin(content string) bool {
	trees := map[string]*parse.Tree{}
	// The top-level name must not be defined in the content, or Parse fails on the duplicate.
	name := "t"
	for strings.Contains(content, name) {
		name += "_"
	}
	tree := parse.New(name)
	tree.Mode = parse.SkipFuncCheck
	if _, err := tree.Parse(content, "", "", trees); err != nil {
		return false // invalid templates are rejected by the other validations
	}
	nonRoot := nonRootDefinitions(trees)
	for n, tr := range trees {
		if tr.Root != nil && listHasExternalURLJoin(tr.Root, !nonRoot[n], !nonRoot[n]) {
			return true
		}
	}
	return false
}

// nonRootDefinitions returns the definitions that are called with something other than the root data, such
// as {{ template "x" .CommonLabels }}. Inside them .ExternalURL is not the root field. A definition called
// both ways is included, so the check errs on the side of not rejecting. Definitions that are never called
// receive the root data, as when they are used as a notification template.
func nonRootDefinitions(trees map[string]*parse.Tree) map[string]bool {
	nonRoot := map[string]bool{}
	for changed := true; changed; {
		changed = false
		for name, tr := range trees {
			if tr.Root == nil {
				continue
			}
			root := !nonRoot[name]
			forEachTemplateCall(tr.Root, root, root, func(callee string, passesRoot bool) {
				if !passesRoot && !nonRoot[callee] {
					nonRoot[callee] = true
					changed = true
				}
			})
		}
	}
	return nonRoot
}

// forEachTemplateCall calls fn for every {{ template "name" arg }} in the list. passesRoot is true when
// arg is exactly . or $ and that value is the root data. dotIsRoot and dollarIsRoot tell whether . and $ are
// the root data at that point.
func forEachTemplateCall(list *parse.ListNode, dotIsRoot, dollarIsRoot bool, fn func(name string, passesRoot bool)) {
	if list == nil {
		return
	}
	for _, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.TemplateNode:
			fn(n.Name, passesRootData(n.Pipe, dotIsRoot, dollarIsRoot))
		case *parse.IfNode:
			forEachTemplateCall(n.List, dotIsRoot, dollarIsRoot, fn)
			forEachTemplateCall(n.ElseList, dotIsRoot, dollarIsRoot, fn)
		case *parse.RangeNode:
			forEachTemplateCall(n.List, false, dollarIsRoot, fn)
			forEachTemplateCall(n.ElseList, dotIsRoot, dollarIsRoot, fn)
		case *parse.WithNode:
			forEachTemplateCall(n.List, passesRootData(n.Pipe, dotIsRoot, dollarIsRoot), dollarIsRoot, fn)
			forEachTemplateCall(n.ElseList, dotIsRoot, dollarIsRoot, fn)
		}
	}
}

// passesRootData reports whether the argument of a template call is exactly . or $ and holds the root data.
func passesRootData(pipe *parse.PipeNode, dotIsRoot, dollarIsRoot bool) bool {
	if pipe == nil || len(pipe.Decl) > 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
		return false
	}
	switch arg := pipe.Cmds[0].Args[0].(type) {
	case *parse.DotNode:
		return dotIsRoot
	case *parse.VariableNode:
		return len(arg.Ident) == 1 && arg.Ident[0] == "$" && dollarIsRoot
	}
	return false
}

// listHasExternalURLJoin walks the list. dotIsRoot is false inside range and with bodies, where only $ is the
// root. dollarIsRoot is false in definitions that are called with something other than the root data.
func listHasExternalURLJoin(list *parse.ListNode, dotIsRoot, dollarIsRoot bool) bool {
	if list == nil {
		return false
	}
	for i, node := range list.Nodes {
		switch n := node.(type) {
		case *parse.ActionNode:
			if i+1 < len(list.Nodes) && printsRootExternalURL(n.Pipe, dotIsRoot, dollarIsRoot) {
				if next, ok := list.Nodes[i+1].(*parse.TextNode); ok && bytes.HasPrefix(next.Text, []byte("/")) {
					return true
				}
			}
		case *parse.IfNode:
			if listHasExternalURLJoin(n.List, dotIsRoot, dollarIsRoot) || listHasExternalURLJoin(n.ElseList, dotIsRoot, dollarIsRoot) {
				return true
			}
		case *parse.RangeNode:
			if listHasExternalURLJoin(n.List, false, dollarIsRoot) || listHasExternalURLJoin(n.ElseList, dotIsRoot, dollarIsRoot) {
				return true
			}
		case *parse.WithNode:
			if listHasExternalURLJoin(n.List, passesRootData(n.Pipe, dotIsRoot, dollarIsRoot), dollarIsRoot) || listHasExternalURLJoin(n.ElseList, dotIsRoot, dollarIsRoot) {
				return true
			}
		}
	}
	return false
}

// printsRootExternalURL reports whether the pipeline is exactly .ExternalURL (when dot is the root) or $.ExternalURL (when $ is the root).
func printsRootExternalURL(pipe *parse.PipeNode, dotIsRoot, dollarIsRoot bool) bool {
	if pipe == nil || len(pipe.Decl) > 0 || len(pipe.Cmds) != 1 || len(pipe.Cmds[0].Args) != 1 {
		return false
	}
	switch arg := pipe.Cmds[0].Args[0].(type) {
	case *parse.FieldNode:
		return dotIsRoot && len(arg.Ident) == 1 && arg.Ident[0] == "ExternalURL"
	case *parse.VariableNode:
		return dollarIsRoot && len(arg.Ident) == 2 && arg.Ident[0] == "$" && arg.Ident[1] == "ExternalURL"
	}
	return false
}

// NewTemplateGroup creates a new TemplateGroup with the specified UID, name, content, kind, and provenance.
// If the UID is empty, it generates the one that a template without a UID has, see TemplateUID.
func NewTemplateGroup(uid ResourceUID, name, content string, kind TemplateKind, provenance models.Provenance) TemplateGroup {
	if uid == "" {
		uid = TemplateUID(kind, name)
	}
	return TemplateGroup{
		ResourceMetadata: ResourceMetadata{
			UID:     uid,
			Version: calculateTemplateFingerprint(content),
			Manager: models.ProvenanceToManagerProperties(provenance),
		},
		Title:   name,
		Content: content,
		Kind:    kind,
	}
}

// TemplateFilesToTemplates converts a map of template files to a map of TemplateGroups.
// UIDs are generated deterministically based on the template name.
func TemplateFilesToTemplates(templateFiles map[string]string, kind TemplateKind) map[ResourceUID]TemplateGroup {
	if templateFiles == nil {
		return nil
	}

	templates := make(map[ResourceUID]TemplateGroup, len(templateFiles))
	for name, content := range templateFiles {
		tmpl := NewTemplateGroup("", name, content, kind, models.ProvenanceNone)
		templates[tmpl.UID] = tmpl
	}
	return templates
}

// TemplatesToTemplateFiles converts a map of TemplateGroups to a map of template files.
func TemplatesToTemplateFiles(templates map[ResourceUID]TemplateGroup) map[string]string {
	if templates == nil {
		return nil
	}

	templateFiles := make(map[string]string, len(templates))
	for _, tg := range templates {
		templateFiles[tg.Title] = tg.Content
	}
	return templateFiles
}

// ManagedTemplatesToTemplates converts a ManagedTemplates map (keyed by UID) to the internal TemplateGroup map.
// An empty or invalid UID is replaced by a deterministically generated one, see ResolveTemplateUID.
// A kind and title are unique among the stored templates because creating, updating and promoting templates check it,
// which is not checked again here.
func ManagedTemplatesToTemplates(managed map[string]store.PostableApiTemplateDB) map[ResourceUID]TemplateGroup {
	if managed == nil {
		return nil
	}
	out := make(map[ResourceUID]TemplateGroup, len(managed))
	for key, t := range managed {
		kind := TemplateKind(t.Kind)
		uid := ResolveTemplateUID(key, kind, t.Name)
		out[uid] = NewTemplateGroup(uid, t.Name, t.Content, kind, models.ProvenanceNone)
	}
	return out
}

// TemplatesToManagedTemplates converts the internal TemplateGroup map to a ManagedTemplates map keyed by UID.
func TemplatesToManagedTemplates(templates map[ResourceUID]TemplateGroup) map[string]store.PostableApiTemplateDB {
	if templates == nil {
		return nil
	}
	out := make(map[string]store.PostableApiTemplateDB, len(templates))
	for uid, tg := range templates {
		out[string(uid)] = store.PostableApiTemplateDB{
			Name:    tg.Title,
			Content: tg.Content,
			Kind:    string(tg.Kind),
		}
	}
	return out
}

// ValidateTemplateUID validates a template UID: non-empty, no ':', a valid DNS-1123 subdomain, and not longer than
// ualert.UIDMaxLength. Mirrors ValidateTimeIntervalUID.
func ValidateTemplateUID(uid string) error {
	if strings.TrimSpace(uid) == "" {
		return fmt.Errorf("template uid is required")
	}
	if strings.Contains(uid, ":") {
		return fmt.Errorf("template uid cannot contain invalid character ':'")
	}
	if len(uid) > ualert.UIDMaxLength {
		return fmt.Errorf("template uid cannot be longer than %d characters", ualert.UIDMaxLength)
	}
	if errs := k8svalidation.IsDNS1123Subdomain(uid); len(errs) > 0 {
		return fmt.Errorf("template uid must be a valid DNS subdomain: %s", strings.Join(errs, ", "))
	}
	return nil
}

// ResolveTemplateUID is the UID of a stored template: the stored one, unless it is not a valid UID, in which case it is
// the one that the template has without one.
//
// Templates used to be stored under a UID derived from their kind and title that was not always valid, this is
// replaced the next time they are saved.
func ResolveTemplateUID(storedUID string, kind TemplateKind, name string) ResourceUID {
	if ValidateTemplateUID(storedUID) != nil {
		return TemplateUID(kind, name)
	}
	return ResourceUID(storedUID)
}

// TemplateUID derives a deterministic UID from the kind and title of a template. It exists only for templates whose
// persisted UID is absent or invalid.
//
// The kind is part of the calculation because a Grafana and a Mimir template can have
// the same title. Note that imported templates do not get their UID from here, see merge.MergeTemplates.
//
// The result is a fixed-length lowercase base36 string so it is always a valid Kubernetes name.
func TemplateUID(kind TemplateKind, name string) ResourceUID {
	h := sha256.Sum256([]byte("template\x00" + string(kind) + "\x00" + name))
	n := new(big.Int).SetBytes(h[:16])
	return ResourceUID(fmt.Sprintf("%025s", n.Text(36)))
}

func CalculateTemplateFingerprint(tmpl TemplateGroup) string {
	return calculateTemplateFingerprint(tmpl.Content)
}

func calculateTemplateFingerprint(t string) string {
	sum := fnv.New64()
	_, _ = sum.Write(unsafe.Slice(unsafe.StringData(t), len(t))) //nolint:gosec
	return fmt.Sprintf("%016x", sum.Sum64())
}
