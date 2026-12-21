package ticket

import (
	"net/http"
	"net/url"
	"strings"
)

func encodeFilename(name string) string { return strings.ReplaceAll(url.QueryEscape(name), "+", "%20") }
func types() []object {
	out := []object{}
	for _, name := range issueTypes {
		out = append(out, typeJSON(name))
	}
	return out
}
func statuses() []object { return []object{statusJSON(1), statusJSON(2), statusJSON(3)} }
func (s *Server) getTypes(w http.ResponseWriter, _ *http.Request, _ actor) error {
	writeJSON(w, 200, types())
	return nil
}
func (s *Server) getStatuses(w http.ResponseWriter, _ *http.Request, _ actor) error {
	writeJSON(w, 200, statuses())
	return nil
}
func (s *Server) getPriorities(w http.ResponseWriter, _ *http.Request, _ actor) error {
	all := []object{}
	for _, p := range priorities {
		all = append(all, priorityJSON(p))
	}
	writeJSON(w, 200, all)
	return nil
}
func (s *Server) projectStatuses(w http.ResponseWriter, r *http.Request, a actor) error {
	if _, err := findProject(r.Context(), s.db, a, r.PathValue("project")); err != nil {
		return err
	}
	all := types()
	for _, t := range all {
		t["statuses"] = statuses()
	}
	writeJSON(w, 200, all)
	return nil
}

type field struct {
	key, name, kind string
	required        bool
}

var fields = []field{
	{"summary", "Summary", "string", true}, {"description", "Description", "string", false}, {"issuetype", "Issue Type", "issuetype", true},
	{"project", "Project", "project", true}, {"priority", "Priority", "priority", false}, {"assignee", "Assignee", "user", false},
	{"parent", "Parent", "issuelink", false}, {"labels", "Labels", "array", false}, {"storyPoints", "Story points", "number", false},
}

func metadata() []object {
	all := []object{}
	for _, f := range fields {
		item := object{"fieldId": f.key, "key": f.key, "id": f.key, "name": f.name, "required": f.required, "schema": object{"type": f.kind, "system": f.key}, "operations": []string{"set"}}
		all = append(all, item)
	}
	return all
}
func (s *Server) getFields(w http.ResponseWriter, _ *http.Request, _ actor) error {
	writeJSON(w, 200, metadata())
	return nil
}
func (s *Server) createTypes(w http.ResponseWriter, r *http.Request, a actor) error {
	p, err := findProject(r.Context(), s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	if checkErr := mayWrite(p); checkErr != nil {
		return checkErr
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	all := types()
	values, _ := slice(all, start, limit)
	writeJSON(w, 200, object{"issueTypes": values, "startAt": start, "maxResults": limit, "total": len(all)})
	return nil
}
func (s *Server) createFields(w http.ResponseWriter, r *http.Request, a actor) error {
	p, err := findProject(r.Context(), s.db, a, r.PathValue("project"))
	if err != nil {
		return err
	}
	if checkErr := mayWrite(p); checkErr != nil {
		return checkErr
	}
	if _, err = selectName(r.PathValue("type"), issueTypes); err != nil {
		return missing()
	}
	start, limit, err := page(r, 100)
	if err != nil {
		return err
	}
	all := metadata()
	values, _ := slice(all, start, limit)
	writeJSON(w, 200, object{"fields": values, "startAt": start, "maxResults": limit, "total": len(all)})
	return nil
}
func (s *Server) editMeta(w http.ResponseWriter, r *http.Request, a actor) error {
	p, err := findIssueProject(r.Context(), s.db, a, r.PathValue("issue"))
	if err != nil {
		return err
	}
	if checkErr := mayWrite(p); checkErr != nil {
		return checkErr
	}
	all := object{}
	for _, m := range metadata() {
		all[m["key"].(string)] = m
	}
	writeJSON(w, 200, object{"fields": all})
	return nil
}
