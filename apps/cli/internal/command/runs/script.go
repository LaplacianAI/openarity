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
		value = unescapedHTML(value)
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

// unescapedHTML is JSON with the escapes Go's encoder adds for HTML, \u003c,
// \u003e and \u0026, read back as the characters they stand for, as a
// person reads them. An escaped backslash before one is left alone: \\u003c
// is a backslash and the text u003c. Nothing else changes, so the keys keep
// their order and every other escape stays.
func unescapedHTML(b []byte) []byte {
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' || i+1 >= len(b) {
			out = append(out, b[i])
			continue
		}
		if r, ok := decodedHTMLEscape(b[i+1:]); ok {
			out = append(out, r)
			i += 5
			continue
		}
		out = append(out, b[i], b[i+1])
		i++
	}
	return out
}

// decodedHTMLEscape is the character an escape after a backslash stands for,
// when it is one of the three Go adds for HTML.
func decodedHTMLEscape(rest []byte) (byte, bool) {
	if len(rest) < 5 {
		return 0, false
	}
	switch strings.ToLower(string(rest[:5])) {
	case "u003c":
		return '<', true
	case "u003e":
		return '>', true
	case "u0026":
		return '&', true
	}
	return 0, false
}
