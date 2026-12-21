package libticket

import (
	"context"
	"net/http"
	"net/url"
)

// WorkStatus is a reporting status. Blocked maps to In Progress and rejected
// maps to Done in the issue workflow.
type WorkStatus string

const (
	WorkTodo     WorkStatus = "todo"
	WorkDoing    WorkStatus = "doing"
	WorkBlocked  WorkStatus = "blocked"
	WorkDone     WorkStatus = "done"
	WorkRejected WorkStatus = "rejected"
)

// WorkReport holds progress and optionally the status or reason work is blocked.
type WorkReport struct {
	Status   WorkStatus `json:"status,omitempty"`
	Progress *int       `json:"progress,omitempty"`
	Blocker  *string    `json:"blocker,omitempty"`
}

// TaskReport updates the issue associated with ID, or creates one if Title is
// supplied for a new ID. Omitted fields leave existing values intact.
type TaskReport struct {
	ID          string  `json:"id"`
	Title       *string `json:"title,omitempty"`
	Description *string `json:"description,omitempty"`
	WorkReport
}

type TaskReceipt struct {
	TaskID string `json:"taskId"`
	Key    string `json:"key"`
}

func taskPath(project string) string {
	return "/ticket/project/" + url.PathEscape(project) + "/tasks"
}

func (c *Client) GetTask(ctx context.Context, project, taskID string) (Issue, error) {
	return requestJSON[Issue](ctx, c, http.MethodGet, withQuery(taskPath(project), url.Values{"id": {taskID}}), nil)
}

// ReportTasks applies the supplied reports in one transaction. Omitted tasks
// are retained. Retrying a task ID updates the same issue within the project.
func (c *Client) ReportTasks(ctx context.Context, project string, tasks []TaskReport) ([]TaskReceipt, error) {
	if tasks == nil {
		tasks = []TaskReport{}
	}
	page, err := requestJSON[struct{ Values []TaskReceipt }](ctx, c, http.MethodPut, taskPath(project), tasks)
	return page.Values, err
}
