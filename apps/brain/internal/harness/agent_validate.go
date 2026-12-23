package harness

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/LaplacianAI/openarity/apps/brain/internal/names"
)

const (
	maxTokenBudget = 100_000_000
)

var toolName = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,64}$`)

// Validate is whether req is an agent the brain can run, as a new agent's.
func Validate(req Request, loops []string) error {
	return ValidateKeeping(req, loops, "")
}

// ValidateKeeping is Validate for a change to an agent whose stored name is
// kept: its name is checked by CheckName against kept, the rest as Validate
// checks it.
func ValidateKeeping(req Request, loops []string, kept string) error {
	if err := CheckName(req.Name, kept); err != nil {
		return err
	}
	return ValidateBody(req, loops)
}

// CheckName is whether name may be an agent's. kept is the stored name of the
// agent being changed, or "" for a new one: a name equal to it is taken as it
// is, so an agent stored before the name rule (with a tab in its name, say)
// can be changed without a rename. A new name must keep the rule, and no
// agent may be called orchestrator.
func CheckName(name, kept string) error {
	switch {
	case strings.EqualFold(name, "orchestrator"):
		return errors.New("orchestrator is the built-in hub's name; choose another")
	case kept != "" && name == kept:
		return nil
	case !agentName(name):
		return errNameRefused
	}
	if _, mark := names.Marked(name); mark != "" {
		return fmt.Errorf("name must not end in%s: that is how an agent is told of a person or a bot in its chat", mark)
	}
	return nil
}

// errNameRefused is what a name that is not an agent's is refused with.
var errNameRefused = fmt.Errorf("name must be 1-%d characters with no space at either end, no control character and no line break", names.Max)

// ValidateBody is whether everything in req but its name is an agent the
// brain can run: a caller that knows the stored name only later checks the
// body first and the name with CheckName once it does.
func ValidateBody(req Request, loops []string) error {
	switch {
	case req.Pattern == "":
		return errors.New("pattern is required")
	case !slices.Contains(loops, req.Pattern):
		return fmt.Errorf("pattern must be a loop the brain runs: %s", strings.Join(loops, ", "))
	case req.MaxSteps <= 0:
		return errors.New("max_steps must be greater than 0")
	case req.SteerContinuations < 0:
		return errors.New("steer_continuations must not be negative")
	case req.TokenBudget != nil && (*req.TokenBudget <= 0 || *req.TokenBudget > maxTokenBudget):
		return fmt.Errorf("token_budget must be between 1 and %d", maxTokenBudget)
	case hasNUL(req.Description, req.Instructions):
		return errors.New("description and instructions must not contain a NUL character")
	}

	if err := checkModel("model", req.Model.Name, &req.Model.MaxTokens, req.Model.Temperature); err != nil {
		return err
	}
	if err := checkOutput(req); err != nil {
		return err
	}
	if err := checkGrants(req); err != nil {
		return err
	}
	return checkDelegation(req)
}

func hasNUL(values ...string) bool {
	for _, v := range values {
		if strings.ContainsRune(v, 0) {
			return true
		}
	}
	return false
}

func checkModel(field, name string, maxTokens *int32, temperature *float64) error {
	switch {
	case name == "" || strings.TrimSpace(name) != name || hasNUL(name):
		return fmt.Errorf("%s.name must name a model", field)
	case maxTokens != nil && *maxTokens <= 0:
		return fmt.Errorf("%s.max_tokens must be greater than 0", field)
	case temperature != nil && (*temperature < 0 || *temperature > 2):
		return fmt.Errorf("%s.temperature must be between 0 and 2", field)
	}
	return nil
}

func checkOutput(req Request) error {
	o := req.OutputSchema
	if o == nil {
		switch {
		case req.Parser:
			return errors.New("parser needs an output_schema to parse into")
		case req.ParserModel != nil:
			return errors.New("parser_model needs an output_schema, or nothing would be parsed")
		}
		return nil
	}

	switch {
	case !req.Parser && req.ParserModel != nil:
		return errors.New("parser_model is set but parser is false, so it would never be called")
	case o.Name == "" || hasNUL(o.Name, o.Description):
		return errors.New("output_schema.name is required, and names the schema to the model")
	case !isObject(o.JSON):
		return errors.New("output_schema.json must be a JSON object: the schema the answer has to fit")
	case bytes.Contains(o.JSON, []byte(`\u0000`)):
		return errors.New("output_schema.json must not contain a NUL character")
	}

	if req.ParserModel == nil {
		return nil
	}
	return checkModel("parser_model", req.ParserModel.Name, req.ParserModel.MaxTokens, req.ParserModel.Temperature)
}

func isObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}

func checkGrants(req Request) error {
	servers := map[uuid.UUID]bool{}
	for _, g := range req.MCPServers {
		if servers[g.ID] {
			return fmt.Errorf("mcp_servers grants %s twice", g.ID)
		}
		servers[g.ID] = true

		if g.Allow != nil && len(g.Allow) == 0 {
			return fmt.Errorf("mcp_servers %s has an empty allow: leave allow out to grant every tool", g.ID)
		}

		tools := map[string]bool{}
		for _, name := range g.Allow {
			if !toolName.MatchString(name) {
				return fmt.Errorf("mcp_servers %s allows a name that is not 1-64 letters, digits, hyphens or underscores", g.ID)
			}
			if tools[name] {
				return fmt.Errorf("mcp_servers %s allows %s twice", g.ID, name)
			}
			tools[name] = true
		}
	}

	skills := map[uuid.UUID]bool{}
	for _, id := range req.Skills {
		if skills[id] {
			return fmt.Errorf("skills grants %s twice", id)
		}
		skills[id] = true
	}
	return nil
}

func delegationOf(req Request) string {
	if req.Delegation == nil {
		return "none"
	}
	return *req.Delegation
}

func checkDelegation(req Request) error {
	switch d := delegationOf(req); {
	case d != "team" && d != "listed" && d != "none":
		return errors.New("delegation must be team, listed or none")
	case d != "listed" && len(req.Delegates) > 0:
		return errors.New("delegates are only read when delegation is listed")
	}

	seen := map[uuid.UUID]bool{}
	for _, id := range req.Delegates {
		if seen[id] {
			return fmt.Errorf("delegates lists %s twice", id)
		}
		seen[id] = true
	}
	return nil
}

// agentName is whether name may be an agent's: not empty, no space at either
// end, and within the rule every name keeps (names.Fits): it is drawn on one
// line before an agent's words, in prompts and in delegate lists.
func agentName(name string) bool {
	return name != "" && strings.TrimSpace(name) == name && names.Fits(name)
}
