package runs

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
)

// cell is what run_code returned: how the script ended, what it returned or
// threw, how many calls it made and what it logged. Every field is the
// script's, so each passes through cli.Lines before it is printed.
type cell struct {
	Status string          `json:"status"`
	Value  json.RawMessage `json:"value"`
	Error  *struct {
		Name    string `json:"name"`
		Message string `json:"message"`
		Frame   string `json:"frame"`
	} `json:"error"`
	Calls   int    `json:"calls"`
	Clipped bool   `json:"clipped"`
	Logs    string `json:"logs"`
}

// cellIn is output read as run_code's result; false when it is not one, as
// a script refused before it ran is not.
func cellIn(output string) (cell, bool) {
	var c cell
	if json.Unmarshal([]byte(output), &c) != nil {
		return cell{}, false
	}
	switch c.Status {
	case "ok", "error", "timeout", "limit":
		return c, true
	}
	return cell{}, false
}

// cellRows is a script's outcome on one line, then what it returned or
// threw, then what it logged.
func cellRows(c cell) (string, []string) {
	calls := plural(c.Calls, "call")
	var summary string
	switch c.Status {
	case "ok":
		summary = "ok · " + calls
	case "timeout":
		summary = "ran out of time · " + calls
	case "limit":
		summary = "hit a limit · " + calls
	default:
		summary = "failed · " + calls
	}
	var rows []string
	if c.Error != nil {
		head := strings.TrimSpace(cli.Line(c.Error.Name) + ": " + cli.Line(c.Error.Message))
		rows = append(rows, strings.TrimPrefix(head, ": "))
		if c.Error.Frame != "" {
			rows = append(rows, "at "+cli.Line(c.Error.Frame))
		}
	}
	if len(c.Value) > 0 && string(c.Value) != "null" {
		value := c.Value
		var pretty bytes.Buffer
		if json.Indent(&pretty, value, "", "  ") == nil {
			value = pretty.Bytes()
		}
		label := "returned:"
		if c.Clipped {
			label = "returned (cut):"
		}
		rows = append(rows, label)
		rows = append(rows, trimBlank(cli.Lines(string(value)))...)
	}
	if logs := trimBlank(cli.Lines(c.Logs)); len(logs) > 0 {
		rows = append(rows, "logged:")
		rows = append(rows, logs...)
	}
	return summary, rows
}

// scriptSize is a run_code call's script as its call line shows it: how many
// lines, not the script itself.
func scriptSize(args string) string {
	rows := sourceRows(args)
	if len(rows) == 0 {
		return ""
	}
	return plural(len(rows), "line")
}

// sourceRows is the script a run_code call ran, line by line.
func sourceRows(args string) []string {
	var a struct {
		Source string `json:"source"`
	}
	if json.Unmarshal([]byte(args), &a) != nil {
		return nil
	}
	return trimBlank(cli.Lines(a.Source))
}
