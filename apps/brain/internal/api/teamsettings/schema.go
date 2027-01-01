package teamsettings

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type modelRef struct {
	Name        string   `json:"name"`
	MaxTokens   int32    `json:"max_tokens"`
	Temperature *float64 `json:"temperature,omitempty"`
}

type search struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	KeySet   bool    `json:"key_set"`
}

// sandbox is where the team's command MCP servers run. The key is never
// shown. A room starts from one of the brain's images, or the team's own.
type sandbox struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	Template *string `json:"template"`
	KeySet   bool    `json:"key_set"`
	// How long a stopped workspace keeps its files, and how long one may go
	// unused before it is stopped; null idle minutes is the deployment's.
	KeepHours   int32  `json:"keep_hours"`
	IdleMinutes *int32 `json:"idle_minutes"`
	// WorkspaceSize is the team's size for its workspace rooms; null is the
	// provider's own.
	WorkspaceSize *size `json:"workspace_size"`
	// RoomImage is the image the team's rooms start from: lite, standard or
	// own; OwnImage is the own image's reference, null with any other.
	RoomImage string  `json:"room_image"`
	OwnImage  *string `json:"own_image"`
	// TemplateBuild is the room template the brain builds in an E2B team's
	// account, when the team names none of its own; null otherwise, or when
	// none has been asked for yet.
	TemplateBuild *templateBuild `json:"template_build"`
}

// templateBuild is one build of the room template: building, ready or
// failed, with E2B's reason for a failure.
type templateBuild struct {
	Name      string    `json:"name"`
	Status    string    `json:"status"`
	Error     *string   `json:"error"`
	UpdatedAt time.Time `json:"updated_at"`
}

// browser is what the team's runs drive pages in. The key is never shown.
type browser struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	KeySet   bool    `json:"key_set"`
}

type hubRef struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

type settings struct {
	Model       *modelRef `json:"model"`
	Search      search    `json:"search"`
	Sandbox     sandbox   `json:"sandbox"`
	Browser     browser   `json:"browser"`
	Improvement bool      `json:"improvement"`
	// The model that judges and digests runs; null is the team's model.
	JudgeModel             *modelRef `json:"judge_model"`
	ImprovementSampleShare int16     `json:"improvement_sample_share"`
	ImprovementDailyPasses int16     `json:"improvement_daily_passes"`
	// What a pass may spend: tokens across its tries, the screen's
	// included, and minutes for each try.
	ImprovementPassTokens  int32 `json:"improvement_pass_tokens"`
	ImprovementPassMinutes int16 `json:"improvement_pass_minutes"`
	// The judged runs an agent needs since its last pass for a daily pass.
	ImprovementDailyRuns int16 `json:"improvement_daily_runs"`
	// The efficiency pass, and its numbers. It runs only while
	// improvement is on.
	ImprovementEfficiency         bool  `json:"improvement_efficiency"`
	ImprovementEfficiencyRuns     int16 `json:"improvement_efficiency_runs"`
	ImprovementEfficiencyDays     int16 `json:"improvement_efficiency_days"`
	ImprovementEfficiencySpread   int16 `json:"improvement_efficiency_spread"`
	ImprovementEfficiencyMarkRuns int16 `json:"improvement_efficiency_mark_runs"`
	ImprovementEfficiencyMargin   int16 `json:"improvement_efficiency_margin"`
	// Trying each proposal on past runs before it is decided, and what a
	// try may spend. It runs only while improvement is on.
	ImprovementReplay        bool  `json:"improvement_replay"`
	ImprovementReplayRuns    int16 `json:"improvement_replay_runs"`
	ImprovementReplayTokens  int32 `json:"improvement_replay_tokens"`
	ImprovementReplayMinutes int16 `json:"improvement_replay_minutes"`
	ImprovementReplayDaily   int16 `json:"improvement_replay_daily"`
	// When the switch last went on; runs before it are never judged.
	ImprovementSince *time.Time `json:"improvement_since"`
	// What the team's agents remember: the switch, people's own memory's
	// switch, a memory's most characters, an always block's most bytes, and
	// the most memories one owner keeps.
	Memory            bool  `json:"memory"`
	MemoryUser        bool  `json:"memory_user"`
	MemoryMaxChars    int16 `json:"memory_max_chars"`
	MemoryAlwaysBytes int32 `json:"memory_always_bytes"`
	MemoryMaxPerOwner int32 `json:"memory_max_per_owner"`
	// MemoryLearn is whether finished conversations are read for what agents
	// should remember, and since when.
	MemoryLearn      bool       `json:"memory_learn"`
	MemoryLearnSince *time.Time `json:"memory_learn_since"`
	// Whether the team's agents may hand work to each other in a
	// conversation, and how many hand-overs one chain takes.
	Handovers           bool       `json:"handovers"`
	MaxHandovers        int32      `json:"max_handovers"`
	CompactionMessages  int32      `json:"compaction_messages"`
	CompactionTokensMin int32      `json:"compaction_tokens_min"`
	CompactionTokensMax int32      `json:"compaction_tokens_max"`
	Hub                 *hubRef    `json:"hub"`
	UpdatedAt           *time.Time `json:"updated_at"`
}

type searchRequest struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	APIKey   *string `json:"api_key"`
}

// sandboxRequest is the sandbox to save. Left out of a request, the stored one
// stays: a client that predates sandboxes cannot clear a team's.
type sandboxRequest struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	Template *string `json:"template"`
	APIKey   *string `json:"api_key"`
	// Left out, the stored value stays; for idle minutes and the size, null
	// is the provider's own.
	KeepHours     *int32       `json:"keep_hours"`
	IdleMinutes   maybe[int32] `json:"idle_minutes"`
	WorkspaceSize maybe[size]  `json:"workspace_size"`
	// RoomImage is lite, standard or own; left out, the stored one stays.
	RoomImage *string `json:"room_image"`
	// OwnImage is the reference of the team's own image, built FROM one of
	// the brain's, for room_image own; left out, the stored one stays while
	// the image stays own.
	OwnImage *string `json:"own_image"`
}

// size is a workspace room's memory, CPUs and disk.
type size struct {
	MemoryMB int32 `json:"memory_mb"`
	CPUs     int32 `json:"cpus"`
	DiskMB   int32 `json:"disk_mb"`
}

// maybe tells a value left out of a request from one sent as null: its
// UnmarshalJSON runs only for a key that is present.
type maybe[T any] struct {
	Set   bool
	Value *T
}

func (m *maybe[T]) UnmarshalJSON(b []byte) error {
	m.Set = true
	return json.Unmarshal(b, &m.Value)
}

// browserRequest is the browser to save. Left out of a request, the stored one
// stays, as a sandbox does.
type browserRequest struct {
	Provider string  `json:"provider"`
	URL      *string `json:"url"`
	APIKey   *string `json:"api_key"`
}

type settingsRequest struct {
	Model       *modelRef       `json:"model"`
	Search      searchRequest   `json:"search"`
	Sandbox     *sandboxRequest `json:"sandbox"`
	Browser     *browserRequest `json:"browser"`
	Improvement bool            `json:"improvement"`
	// Left out, the stored judge model stays; null clears it to the team's.
	JudgeModel maybeModel `json:"judge_model"`
	// Left out, the stored share stays.
	ImprovementSampleShare *int16 `json:"improvement_sample_share"`
	// The improver passes a day at most; left out keeps what is stored.
	ImprovementDailyPasses *int16 `json:"improvement_daily_passes"`
	// What a pass may spend; left out keeps what is stored.
	ImprovementPassTokens  *int32 `json:"improvement_pass_tokens"`
	ImprovementPassMinutes *int16 `json:"improvement_pass_minutes"`
	// The judged runs a daily pass waits for; left out keeps what is stored.
	ImprovementDailyRuns *int16 `json:"improvement_daily_runs"`
	// The efficiency pass and its numbers; each left out keeps what is
	// stored.
	ImprovementEfficiency         *bool  `json:"improvement_efficiency"`
	ImprovementEfficiencyRuns     *int16 `json:"improvement_efficiency_runs"`
	ImprovementEfficiencyDays     *int16 `json:"improvement_efficiency_days"`
	ImprovementEfficiencySpread   *int16 `json:"improvement_efficiency_spread"`
	ImprovementEfficiencyMarkRuns *int16 `json:"improvement_efficiency_mark_runs"`
	ImprovementEfficiencyMargin   *int16 `json:"improvement_efficiency_margin"`
	// Trying proposals on past runs, and its numbers; each left out keeps
	// what is stored. Read wider than they are kept, so a number too large
	// is refused with its range rather than as a body that cannot be read.
	ImprovementReplay        *bool  `json:"improvement_replay"`
	ImprovementReplayRuns    *int32 `json:"improvement_replay_runs"`
	ImprovementReplayTokens  *int32 `json:"improvement_replay_tokens"`
	ImprovementReplayMinutes *int32 `json:"improvement_replay_minutes"`
	ImprovementReplayDaily   *int32 `json:"improvement_replay_daily"`
	// Memory's switches and numbers; each left out keeps what is stored.
	// Read wider than kept, so a number too large is refused with its range.
	Memory            *bool  `json:"memory"`
	MemoryUser        *bool  `json:"memory_user"`
	MemoryMaxChars    *int32 `json:"memory_max_chars"`
	MemoryAlwaysBytes *int32 `json:"memory_always_bytes"`
	MemoryMaxPerOwner *int32 `json:"memory_max_per_owner"`
	MemoryLearn       *bool  `json:"memory_learn"`
	// Hand-overs' switch and the most per chain; each left out keeps what
	// is stored.
	Handovers          *bool  `json:"handovers"`
	MaxHandovers       *int32 `json:"max_handovers"`
	CompactionMessages int32  `json:"compaction_messages"`
	// Left out, the stored value stays, as a sandbox does.
	CompactionTokensMin *int32  `json:"compaction_tokens_min"`
	CompactionTokensMax *int32  `json:"compaction_tokens_max"`
	Hub                 *string `json:"hub"`
}

// maybeModel tells a model left out of a request from one sent as null: its
// UnmarshalJSON runs only for a key that is present.
type maybeModel struct {
	Set   bool
	Model *modelRef
}

func (m *maybeModel) UnmarshalJSON(b []byte) error {
	m.Set = true
	return json.Unmarshal(b, &m.Model)
}
