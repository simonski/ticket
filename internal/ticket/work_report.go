package ticket

import (
	"encoding/json"
	"strconv"
	"strings"
)

func applyWorkReport(value any, previous object, status int) (updated object, target int, err error) {
	report, ok := value.(map[string]any)
	if !ok || len(report) == 0 {
		return nil, 0, bad("Provide a work report with status, progress or blocker")
	}
	next := object{}
	for key, value := range previous {
		next[key] = value
	}
	if value, present := report["status"]; present {
		statusName, _ := value.(string)
		switch statusName {
		case "todo":
			status = 1
		case "doing", "blocked":
			status = 2
		case "done", "rejected":
			status = 3
		default:
			return nil, 0, bad("Work status must be todo, doing, blocked, done or rejected")
		}
		delete(next, "status")
		if statusName == "blocked" || statusName == "rejected" {
			next["status"] = statusName
		}
		if statusName != "blocked" {
			delete(next, "blocker")
		}
	}
	for field, value := range report {
		switch field {
		case "status":
		case "progress":
			if value == nil {
				delete(next, field)
				continue
			}
			raw := ""
			if number, ok := value.(json.Number); ok {
				raw = number.String()
			}
			if integer, ok := value.(int); ok {
				raw = strconv.Itoa(integer)
			}
			progress, parseErr := strconv.ParseInt(raw, 10, 64)
			if parseErr != nil || progress < 0 || progress > 100 {
				return nil, 0, bad("Work progress must be an integer from 0 to 100")
			}
			next[field] = progress
		case "blocker":
			text, ok := value.(string)
			if !ok || len(text) > 2000 {
				return nil, 0, bad("Blocker must be a string of at most 2000 characters")
			}
			if text = strings.TrimSpace(text); text == "" {
				delete(next, field)
			} else if next["status"] == "blocked" {
				next[field] = text
			} else {
				return nil, 0, bad("Set the work status to blocked to include a blocker")
			}
		default:
			return nil, 0, bad("Unsupported work report field " + field)
		}
	}
	return next, status, nil
}
