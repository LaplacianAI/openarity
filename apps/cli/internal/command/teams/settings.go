package teams

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/LaplacianAI/openarity/apps/cli/internal/cli"
	"github.com/LaplacianAI/openarity/apps/cli/internal/client"
	"github.com/LaplacianAI/openarity/apps/cli/internal/output/printer"
)

const maxKeyBytes = 4096

// defaultJudgeMaxTokens is the output limit of a judge model named without
// one: a verdict is a few sentences, so this is generous.
const defaultJudgeMaxTokens = 4096

var settingFlags = slices.Concat([]string{
	"model", "max-tokens", "temperature", "no-model",
	"search", "search-url", "search-key-stdin", "no-search-key",
	"improvement", "judge-model", "judge-max-tokens", "judge-temperature", "no-judge-model", "sample-share", "daily-passes", "pass-tokens", "pass-minutes", "daily-runs",
	"efficiency", "efficiency-runs", "efficiency-days", "efficiency-spread", "efficiency-mark-runs", "efficiency-margin",
	"replay", "replay-runs", "replay-tokens", "replay-minutes", "replay-daily",
	"compaction-messages", "compaction-tokens-min", "compaction-tokens-max", "hub", "no-hub",
}, sandboxFlags, []string{
	"browser", "browser-url", "browser-key-stdin", "no-browser-key",
	"memory", "memory-user", "memory-max-chars", "memory-always-bytes", "memory-max-per-owner", "memory-learn",
	"handovers", "max-handovers",
})

// sandboxFlags are the ones that send a sandbox at all. Without any, the
// request leaves it out and the brain keeps the stored one, key and all.
var sandboxFlags = []string{
	"sandbox", "sandbox-url", "sandbox-key-stdin", "e2b-template", "no-e2b-template",
	"keep-stopped-hours", "stop-idle-minutes", "no-stop-idle-minutes", "workspace-memory-mb", "workspace-cpus", "workspace-disk-mb", "no-workspace-size",
	"room-image", "own-image",
}

// minMemoryMBStandard is the least workspace memory the standard room image
// is given, as the brain's sandbox.MinMemoryMBStandard says; checked here too
// so the refusal names the flags rather than the API's fields.
const minMemoryMBStandard = 768

// sizeFlags set a workspace's size, which is sent whole.
var sizeFlags = []string{"workspace-memory-mb", "workspace-cpus", "workspace-disk-mb"}

// browserFlags are the ones that send a browser, as sandboxFlags a sandbox.
var browserFlags = []string{"browser", "browser-url", "browser-key-stdin", "no-browser-key"}

func newSettingsCmd(opts *cli.Options) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "settings",
		Short: "A team's model, web search, sandbox, browser, self-improvement, compaction, memory and hub",
		Long: "Every member can read a team's settings. Changing them needs\n" +
			"team:settings in the team, which only admin holds by default.",
	}
	cmd.AddCommand(newSettingsShowCmd(opts), newSettingsSetCmd(opts))
	return cmd
}

func newSettingsShowCmd(opts *cli.Options) *cobra.Command {
	return &cobra.Command{
		Use:   "show <team>",
		Short: "Show a team's settings",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			s, err := cli.Result(api.GetTeamSettingsWithResponse(cmd.Context(), team))
			if err != nil {
				return err
			}
			return printSettings(opts, s)
		},
	}
}

type settingsFlags struct {
	model       string
	maxTokens   int32
	temperature float64
	noModel     bool
	search      string
	searchURL   string
	keyStdin    bool
	noKey       bool
	improvement string

	judgeModel       string
	judgeMaxTokens   int32
	judgeTemperature float64
	noJudgeModel     bool
	sampleShare      int32
	dailyPasses      int32
	passTokens       int32
	passMinutes      int32
	dailyRuns        int32
	efficiency       string
	effRuns          int32
	effDays          int32
	effSpread        int32
	effMarkRuns      int32
	effMargin        int32
	replay           string
	replayRuns       int32
	replayTokens     int32
	replayMinutes    int32
	replayDaily      int32

	compaction int32
	tokensMin  int32
	tokensMax  int32
	hub        string
	noHub      bool

	memory            string
	memoryUser        string
	memoryMaxChars    int32
	memoryAlwaysBytes int32
	memoryMaxPerOwner int32
	memoryLearn       string
	handovers         string
	maxHandovers      int32

	sandbox         string
	sandboxURL      string
	sandboxKeyStdin bool
	e2bTemplate     string
	noE2BTemplate   bool

	keepHours     int32
	idleMinutes   int32
	noIdleMinutes bool
	memoryMB      int32
	cpus          int32
	diskMB        int32
	noSize        bool
	roomImage     string
	ownImage      string

	browser         string
	browserURL      string
	browserKeyStdin bool
	noBrowserKey    bool
}

func newSettingsSetCmd(opts *cli.Options) *cobra.Command {
	var f settingsFlags

	cmd := &cobra.Command{
		Use:   "set <team>",
		Short: "Change a team's settings",
		Long: "Reads the current settings, changes only the flags given, and saves\n" +
			"the whole. A stored search key is kept unless a new one is given, the\n" +
			"provider changes, or a self-hosted provider's URL moves. The sandbox\n" +
			"and browser keys follow the same rule.\n\n" +
			"The key comes from stdin and nowhere else:\n\n" +
			"    printf %s \"$BRAVE_KEY\" | oa teams settings set platform \\\n" +
			"        --search brave --search-key-stdin\n\n" +
			"    printf %s \"$E2B_KEY\" | oa teams settings set platform \\\n" +
			"        --sandbox e2b --sandbox-key-stdin\n\n" +
			"    oa teams settings set platform --browser lightpanda --browser-url ws://lightpanda:9222\n\n" +
			"There is deliberately no --search-key, --sandbox-key or --browser-key flag. Arguments are readable by\n" +
			"every process on the machine through ps, and they land in shell\n" +
			"history.",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			changed := cmd.Flags().Changed
			if err := f.check(changed); err != nil {
				return err
			}

			// Read before any request, so an empty pipe fails without the
			// brain ever being asked.
			var key, sandboxKey, browserKey *string
			switch {
			case f.keyStdin:
				k, err := readKey(cmd.InOrStdin(), "search key",
					"pipe the key in, or use --no-search-key for an instance without one")
				if err != nil {
					return err
				}
				key = &k
			case f.noKey:
				empty := ""
				key = &empty
			}
			if f.sandboxKeyStdin {
				k, err := readKey(cmd.InOrStdin(), "sandbox key", "pipe the key in")
				if err != nil {
					return err
				}
				sandboxKey = &k
			}
			switch {
			case f.browserKeyStdin:
				k, err := readKey(cmd.InOrStdin(), "browser key",
					"pipe the key in, or use --no-browser-key for a self-hosted browser without one")
				if err != nil {
					return err
				}
				browserKey = &k
			case f.noBrowserKey:
				empty := ""
				browserKey = &empty
			}

			api, err := opts.API(cmd.Context())
			if err != nil {
				return err
			}
			team, err := cli.ResolveTeam(cmd.Context(), api, args[0])
			if err != nil {
				return err
			}

			current, err := cli.Result(api.GetTeamSettingsWithResponse(cmd.Context(), team))
			if err != nil {
				return err
			}

			if err := f.checkSaved(changed, current.Sandbox); err != nil {
				return err
			}
			req := f.apply(changed, current, keys{key, sandboxKey, browserKey})
			body, err := f.body(changed, current, req)
			if err != nil {
				return err
			}
			saved, err := cli.Result(api.SaveTeamSettingsWithBodyWithResponse(cmd.Context(), team,
				"application/json", bytes.NewReader(body)))
			if err != nil {
				return cli.Needs(err, "team:settings")
			}
			return printSettings(opts, saved)
		},
	}

	cmd.Flags().StringVar(&f.model, "model", "", "the model the built-in agents run on, as the gateway names it")
	cmd.Flags().Int32Var(&f.maxTokens, "max-tokens", 0, "the model's output limit per call")
	cmd.Flags().Float64Var(&f.temperature, "temperature", 0, "between 0 and 2")
	cmd.Flags().BoolVar(&f.noModel, "no-model", false, "clear the model, which stops the built-in agents running")
	cmd.Flags().StringVar(&f.search, "search", "",
		"none, searxng, brave, tavily, firecrawl-cloud or firecrawl-oss")
	cmd.Flags().StringVar(&f.searchURL, "search-url", "", "a self-hosted provider's address: searxng or firecrawl-oss")
	cmd.Flags().BoolVar(&f.keyStdin, "search-key-stdin", false, "read the provider's key from stdin")
	cmd.Flags().BoolVar(&f.noKey, "no-search-key", false, "firecrawl-oss only: run the instance with no key")
	cmd.Flags().StringVar(&f.sandbox, "sandbox", "",
		"where command MCP servers run: none, e2b, daytona or sandboxd")
	cmd.Flags().StringVar(&f.sandboxURL, "sandbox-url", "",
		"a self-hosted provider's API address: sandboxd, or a self-hosted daytona")
	cmd.Flags().StringVar(&f.e2bTemplate, "e2b-template", "",
		"e2b only: a template of your own that rooms start from; by default the brain builds its room image in your E2B account")
	cmd.Flags().BoolVar(&f.noE2BTemplate, "no-e2b-template", false, "e2b only: return to the default template")
	cmd.Flags().BoolVar(&f.sandboxKeyStdin, "sandbox-key-stdin", false,
		"read the sandbox provider's key, or sandboxd's token, from stdin")
	cmd.Flags().Int32Var(&f.keepHours, "keep-stopped-hours", 0,
		"how long a stopped workspace keeps its files, 1 to 720 hours; 24 unless set")
	cmd.Flags().Int32Var(&f.idleMinutes, "stop-idle-minutes", 0,
		"stop a running workspace unused this long, 1 to 1440 minutes")
	cmd.Flags().BoolVar(&f.noIdleMinutes, "no-stop-idle-minutes", false, "return to the deployment's idle time")
	cmd.Flags().Int32Var(&f.memoryMB, "workspace-memory-mb", 0,
		"a workspace room's memory, 256 to 65536; set with --workspace-cpus and --workspace-disk-mb. A new size gives each conversation a new workspace, without its files")
	cmd.Flags().Int32Var(&f.cpus, "workspace-cpus", 0, "a workspace room's CPUs, 1 to 16")
	cmd.Flags().Int32Var(&f.diskMB, "workspace-disk-mb", 0, "a workspace room's disk, 256 to 262144")
	cmd.Flags().BoolVar(&f.noSize, "no-workspace-size", false, "return to the provider's own size, which also gives each conversation a new workspace")
	cmd.Flags().StringVar(&f.roomImage, "room-image", "",
		fmt.Sprintf("what the team's rooms start from: %s; %s (a browser, Go and office tools, at least %d MB); or %s, an image of the team's own named by --own-image. A change gives each room a new one, without its files",
			client.RoomImageLite, client.RoomImageStandard, minMemoryMBStandard, client.RoomImageOwn))
	cmd.Flags().StringVar(&f.ownImage, "own-image", "",
		"an image of the team's own for its rooms, built FROM one of Openarity's with the team's tools added, as Docker names it (ghcr.io/acme/room:1, or a digest); sets --room-image own. Not with an e2b template; --room-image lite or standard forgets it. A new reference gives each room a new one, without its files")
	cmd.Flags().StringVar(&f.browser, "browser", "",
		"what runs drive pages in: none, browserless, steel, lightpanda, cdp, browserbase, hyperbrowser, anchor, kernel or brightdata")
	cmd.Flags().StringVar(&f.browserURL, "browser-url", "",
		"a self-hosted browser's address: browserless, steel or lightpanda of your own, or any cdp browser")
	cmd.Flags().BoolVar(&f.browserKeyStdin, "browser-key-stdin", false,
		"read the browser provider's key from stdin; brightdata's is the zone's USER:PASS")
	cmd.Flags().BoolVar(&f.noBrowserKey, "no-browser-key", false, "a self-hosted browser only: reach it with no key")
	cmd.Flags().StringVar(&f.improvement, "improvement", "", "on or off")
	cmd.Flags().StringVar(&f.judgeModel, "judge-model", "",
		"the model that judges and digests runs, as the gateway names it; default is the team's model")
	cmd.Flags().Int32Var(&f.judgeMaxTokens, "judge-max-tokens", 0,
		"the judge model's output limit per call; 4096 when --judge-model is given without it")
	cmd.Flags().Float64Var(&f.judgeTemperature, "judge-temperature", 0, "the judge model's, between 0 and 2")
	cmd.Flags().BoolVar(&f.noJudgeModel, "no-judge-model", false, "judge runs on the team's model again")
	cmd.Flags().Int32Var(&f.sampleShare, "sample-share", 0,
		"the percentage of runs judged done that are learned from anyway, 0 to 100")
	cmd.Flags().Int32Var(&f.dailyPasses, "daily-passes", 0,
		"the most improver passes the team may run in a day (UTC), 1 to 200; 20 until set")
	cmd.Flags().Int32Var(&f.passTokens, "pass-tokens", 0,
		"the tokens an improver pass may spend across its tries, 100000 to 2000000; 400000 until set")
	cmd.Flags().Int32Var(&f.passMinutes, "pass-minutes", 0,
		"the minutes one try at an improver pass may run, 1 to 25; 20 until set")
	cmd.Flags().Int32Var(&f.dailyRuns, "daily-runs", 0,
		"the judged runs an agent needs since its last pass before the daily pass looks at it, 1 to 100; 5 until set")
	cmd.Flags().StringVar(&f.efficiency, "efficiency", "",
		"on or off: a weekly pass that proposes making an agent's good runs cheaper and faster; runs only while --improvement is on")
	cmd.Flags().Int32Var(&f.effRuns, "efficiency-runs", 0,
		"the good runs an agent needs in the window before an efficiency pass looks at it, 10 to 500; 20 until set")
	cmd.Flags().Int32Var(&f.effDays, "efficiency-days", 0,
		"the days of runs an efficiency pass counts, 7 to 60; 14 until set")
	cmd.Flags().Int32Var(&f.effSpread, "efficiency-spread", 0,
		"how far the costliest good runs must sit above the usual one, in percent: 200 is twice, 125 to 1000; 200 until set")
	cmd.Flags().Int32Var(&f.effMarkRuns, "efficiency-mark-runs", 0,
		"the good runs a waste mark must appear in before an efficiency pass looks, 2 to 50 and at most --efficiency-runs; 3 until set")
	cmd.Flags().Int32Var(&f.effMargin, "efficiency-margin", 0,
		"how many bad runs fewer flag an efficiency change worse than any other change, 0 to 3; 1 until set")
	cmd.Flags().StringVar(&f.replay, "replay", "",
		"on or off: try each proposed change on a few of its agent's past runs before it is decided, sending and changing nothing; runs only while --improvement is on")
	cmd.Flags().Int32Var(&f.replayRuns, "replay-runs", 0,
		"the past runs a change is tried on, half it was proposed from and half that went well, 1 to 10; 4 until set")
	cmd.Flags().Int32Var(&f.replayTokens, "replay-tokens", 0,
		"the tokens one try may spend before it is stopped, 20000 to 1000000; 200000 until set")
	cmd.Flags().Int32Var(&f.replayMinutes, "replay-minutes", 0,
		"the minutes one try may take before it is stopped, 1 to 30; 10 until set")
	cmd.Flags().Int32Var(&f.replayDaily, "replay-daily", 0,
		"the tries the team runs a day; past it, changes are shown untried, 1 to 500; 40 until set")
	cmd.Flags().Int32Var(&f.compaction, "compaction-messages", 0, "messages before a transcript compacts, 10 to 10000")
	cmd.Flags().Int32Var(&f.tokensMin, "compaction-tokens-min", 0,
		"the least a run's next request may read before it compacts, 30000 to 1000000")
	cmd.Flags().Int32Var(&f.tokensMax, "compaction-tokens-max", 0,
		"the most a run's next request may read before it compacts, 30000 to 1000000")
	cmd.Flags().StringVar(&f.hub, "hub", "", "the agent every message reaches first, by name")
	cmd.Flags().BoolVar(&f.noHub, "no-hub", false, "return the team to the built-in orchestrator")
	cmd.Flags().StringVar(&f.memory, "memory", "",
		"on or off: off keeps every memory but puts none in a prompt and refuses changes")
	cmd.Flags().StringVar(&f.memoryUser, "memory-user", "", "on or off: the same, for people's own memory alone")
	cmd.Flags().StringVar(&f.memoryLearn, "memory-learn", "",
		"on or off: on reads each conversation once it has gone quiet, private chats too unless their person turned that off, for what agents should remember; a person says yes to each")
	cmd.Flags().Int32Var(&f.memoryMaxChars, "memory-max-chars", 0, "the most characters a memory holds, 100 to 2000")
	cmd.Flags().Int32Var(&f.memoryAlwaysBytes, "memory-always-bytes", 0,
		"the most bytes of one owner's always memories, which go in every prompt, 512 to 8192")
	cmd.Flags().Int32Var(&f.memoryMaxPerOwner, "memory-max-per-owner", 0,
		"the most memories one owner keeps (the team, an agent, a conversation, a person), 10 to 1000")
	cmd.Flags().StringVar(&f.handovers, "handovers", "",
		"on or off: whether agents may hand work to each other in a conversation; off, a tag is a mention")
	cmd.Flags().Int32Var(&f.maxHandovers, "max-handovers", 0,
		"how many hand-overs one chain takes, 1 to 20; 10 until set; a chain keeps the limit it began with")
	return cmd
}

// checkRoomImage holds the room image flags to what the brain takes, in
// the flags' own words; checkSaved holds them to the stored settings.
func (f *settingsFlags) checkRoomImage(changed func(string) bool) error {
	switch {
	case changed("room-image") && !client.RoomImage(f.roomImage).Valid():
		return fmt.Errorf("--room-image is %s, %s or %s, not %q", client.RoomImageLite, client.RoomImageStandard, client.RoomImageOwn, f.roomImage)
	// Said before what own needs, so adding --own-image never meets a second refusal.
	case changed("e2b-template") && f.roomImage == string(client.RoomImageOwn):
		return errors.New("--e2b-template cannot be used with --room-image own: a template of the team's own is already its rooms' image")
	case !changed("own-image"):
		return nil
	case strings.TrimSpace(f.ownImage) == "":
		return errors.New("--own-image takes an image's reference, such as ghcr.io/acme/room:1")
	case changed("room-image") && f.roomImage != string(client.RoomImageOwn):
		return fmt.Errorf("--own-image is for --room-image %s; --room-image %s leaves the team's own image", client.RoomImageOwn, f.roomImage)
	case changed("e2b-template"):
		return errors.New("--own-image cannot be used with --e2b-template: a template of the team's own is already its rooms' image")
	}
	return nil
}

// checkSaved refuses, in the flags' own words, a sandbox change the brain
// would refuse for the stored settings, which apply keeps wherever the flags
// leave them: an own image and an E2B template are one or the other, and own
// needs a reference, sent or stored.
func (f *settingsFlags) checkSaved(changed func(string) bool, cur client.SandboxSettings) error {
	switched := changed("sandbox") && client.SandboxProvider(f.sandbox) != cur.Provider
	keepsTemplate := cur.Template != nil && !switched && !f.noE2BTemplate && !changed("e2b-template")
	switch {
	case changed("own-image") && keepsTemplate:
		return fmt.Errorf("--own-image cannot be used while the team has the e2b template %q: add --no-e2b-template", cli.Safe(*cur.Template))
	case f.roomImage == string(client.RoomImageOwn) && !changed("own-image") && cur.OwnImage == nil:
		return fmt.Errorf("--room-image %s needs --own-image, the image's reference, such as ghcr.io/acme/room:1", client.RoomImageOwn)
	case changed("e2b-template") && cur.RoomImage == client.RoomImageOwn && !changed("room-image"):
		return errors.New("--e2b-template cannot be used while the team's rooms start from its own image: add --room-image lite or standard")
	}
	return nil
}

func (f *settingsFlags) check(changed func(string) bool) error {
	some := false
	for _, name := range settingFlags {
		some = some || changed(name)
	}
	roomErr := f.checkRoomImage(changed)
	switch {
	case !some:
		return errors.New("name at least one setting to change; --help lists them")
	case f.noModel && (changed("model") || changed("max-tokens") || changed("temperature")):
		return errors.New("--no-model cannot be combined with --model, --max-tokens or --temperature")
	case f.keyStdin && f.noKey:
		return errors.New("--search-key-stdin and --no-search-key contradict each other")
	case changed("e2b-template") && f.noE2BTemplate:
		return errors.New("--e2b-template and --no-e2b-template contradict each other")
	case changed("e2b-template") && strings.TrimSpace(f.e2bTemplate) == "":
		return errors.New("--e2b-template takes a template's name; --no-e2b-template returns to the default")
	case f.browserKeyStdin && f.noBrowserKey:
		return errors.New("--browser-key-stdin and --no-browser-key contradict each other")
	case countTrue(f.keyStdin, f.sandboxKeyStdin, f.browserKeyStdin) > 1:
		return errors.New("stdin holds one key: set the search, sandbox and browser keys in separate commands")
	case changed("improvement") && f.improvement != "on" && f.improvement != "off":
		return fmt.Errorf("--improvement takes on or off, not %q", f.improvement)
	case f.noJudgeModel && (changed("judge-model") || changed("judge-max-tokens") || changed("judge-temperature")):
		return errors.New("--no-judge-model cannot be combined with --judge-model, --judge-max-tokens or --judge-temperature")
	case changed("judge-model") && strings.TrimSpace(f.judgeModel) == "":
		return errors.New("--judge-model takes a model's name; --no-judge-model returns to the team's model")
	case changed("sample-share") && (f.sampleShare < 0 || f.sampleShare > 100):
		return fmt.Errorf("--sample-share is a percentage, 0 to 100, not %d", f.sampleShare)
	case changed("daily-passes") && (f.dailyPasses < 1 || f.dailyPasses > 200):
		return fmt.Errorf("--daily-passes is a count of passes a day, 1 to 200, not %d", f.dailyPasses)
	case changed("pass-tokens") && (f.passTokens < 100_000 || f.passTokens > 2_000_000):
		return fmt.Errorf("--pass-tokens is a count of tokens, 100000 to 2000000, not %d", f.passTokens)
	case changed("pass-minutes") && (f.passMinutes < 1 || f.passMinutes > 25):
		return fmt.Errorf("--pass-minutes is a count of minutes, 1 to 25, not %d", f.passMinutes)
	case changed("daily-runs") && (f.dailyRuns < 1 || f.dailyRuns > 100):
		return fmt.Errorf("--daily-runs is a count of runs, 1 to 100, not %d", f.dailyRuns)
	case changed("efficiency") && f.efficiency != "on" && f.efficiency != "off":
		return fmt.Errorf("--efficiency takes on or off, not %q", f.efficiency)
	case changed("efficiency-runs") && (f.effRuns < 10 || f.effRuns > 500):
		return fmt.Errorf("--efficiency-runs is a count of good runs, 10 to 500, not %d", f.effRuns)
	case changed("efficiency-days") && (f.effDays < 7 || f.effDays > 60):
		return fmt.Errorf("--efficiency-days is a count of days, 7 to 60, not %d", f.effDays)
	case changed("efficiency-spread") && (f.effSpread < 125 || f.effSpread > 1000):
		return fmt.Errorf("--efficiency-spread is a percentage, 125 to 1000 (200 is twice), not %d", f.effSpread)
	case changed("efficiency-mark-runs") && (f.effMarkRuns < 2 || f.effMarkRuns > 50):
		return fmt.Errorf("--efficiency-mark-runs is a count of good runs, 2 to 50, not %d", f.effMarkRuns)
	case changed("efficiency-mark-runs") && changed("efficiency-runs") && f.effMarkRuns > f.effRuns:
		return fmt.Errorf("--efficiency-mark-runs, %d, cannot be above --efficiency-runs, %d", f.effMarkRuns, f.effRuns)
	case changed("efficiency-margin") && (f.effMargin < 0 || f.effMargin > 3):
		return fmt.Errorf("--efficiency-margin is a count of bad runs, 0 to 3, not %d", f.effMargin)
	case changed("replay") && f.replay != "on" && f.replay != "off":
		return fmt.Errorf("--replay takes on or off, not %q", f.replay)
	case changed("replay-runs") && (f.replayRuns < 1 || f.replayRuns > 10):
		return fmt.Errorf("--replay-runs is a count of past runs, 1 to 10, not %d", f.replayRuns)
	case changed("replay-tokens") && (f.replayTokens < 20_000 || f.replayTokens > 1_000_000):
		return fmt.Errorf("--replay-tokens is a count of tokens, 20000 to 1000000, not %d", f.replayTokens)
	case changed("replay-minutes") && (f.replayMinutes < 1 || f.replayMinutes > 30):
		return fmt.Errorf("--replay-minutes is a count of minutes, 1 to 30, not %d", f.replayMinutes)
	case changed("replay-daily") && (f.replayDaily < 1 || f.replayDaily > 500):
		return fmt.Errorf("--replay-daily is a count of tries, 1 to 500, not %d", f.replayDaily)
	case changed("keep-stopped-hours") && (f.keepHours < 1 || f.keepHours > 720):
		return fmt.Errorf("--keep-stopped-hours is a count of hours, 1 to 720, not %d", f.keepHours)
	case changed("stop-idle-minutes") && (f.idleMinutes < 1 || f.idleMinutes > 1440):
		return fmt.Errorf("--stop-idle-minutes is a count of minutes, 1 to 1440, not %d", f.idleMinutes)
	case roomErr != nil:
		return roomErr
	case f.roomImage == string(client.RoomImageStandard) && changed("workspace-memory-mb") && f.memoryMB < minMemoryMBStandard:
		return fmt.Errorf("--room-image %s needs --workspace-memory-mb of at least %d, not %d", client.RoomImageStandard, minMemoryMBStandard, f.memoryMB)
	case changed("workspace-memory-mb") && (f.memoryMB < 256 || f.memoryMB > 65536):
		return fmt.Errorf("--workspace-memory-mb is 256 to 65536, not %d", f.memoryMB)
	case changed("workspace-cpus") && (f.cpus < 1 || f.cpus > 16):
		return fmt.Errorf("--workspace-cpus is 1 to 16, not %d", f.cpus)
	case changed("workspace-disk-mb") && (f.diskMB < 256 || f.diskMB > 262144):
		return fmt.Errorf("--workspace-disk-mb is 256 to 262144, not %d", f.diskMB)
	case changed("stop-idle-minutes") && f.noIdleMinutes:
		return errors.New("--stop-idle-minutes and --no-stop-idle-minutes contradict each other")
	case slices.ContainsFunc(sizeFlags, changed) && f.noSize:
		return errors.New("--no-workspace-size cannot be combined with a workspace size")
	case slices.ContainsFunc(sizeFlags, changed) && (!changed("workspace-memory-mb") || !changed("workspace-cpus") || !changed("workspace-disk-mb")):
		return errors.New("a workspace size is --workspace-memory-mb, --workspace-cpus and --workspace-disk-mb together")
	case changed("memory") && f.memory != "on" && f.memory != "off":
		return fmt.Errorf("--memory takes on or off, not %q", f.memory)
	case changed("memory-user") && f.memoryUser != "on" && f.memoryUser != "off":
		return fmt.Errorf("--memory-user takes on or off, not %q", f.memoryUser)
	case changed("memory-learn") && f.memoryLearn != "on" && f.memoryLearn != "off":
		return fmt.Errorf("--memory-learn takes on or off, not %q", f.memoryLearn)
	case changed("memory-max-chars") && (f.memoryMaxChars < 100 || f.memoryMaxChars > 2000):
		return fmt.Errorf("--memory-max-chars is 100 to 2000, not %d", f.memoryMaxChars)
	case changed("memory-always-bytes") && (f.memoryAlwaysBytes < 512 || f.memoryAlwaysBytes > 8192):
		return fmt.Errorf("--memory-always-bytes is 512 to 8192, not %d", f.memoryAlwaysBytes)
	case changed("memory-max-per-owner") && (f.memoryMaxPerOwner < 10 || f.memoryMaxPerOwner > 1000):
		return fmt.Errorf("--memory-max-per-owner is 10 to 1000, not %d", f.memoryMaxPerOwner)
	case changed("handovers") && f.handovers != "on" && f.handovers != "off":
		return fmt.Errorf("--handovers takes on or off, not %q", f.handovers)
	case changed("max-handovers") && (f.maxHandovers < 1 || f.maxHandovers > 20):
		return fmt.Errorf("--max-handovers is 1 to 20, not %d", f.maxHandovers)
	case changed("hub") && f.noHub:
		return errors.New("--hub and --no-hub contradict each other")
	case changed("hub") && strings.TrimSpace(f.hub) == "":
		return errors.New("--hub takes an agent's name; --no-hub returns the team to the built-in orchestrator")
	}
	return nil
}

// keys are what was read from stdin, or an empty key meaning none, for each
// part of the settings that takes one; nil keeps the stored key.
type keys struct {
	search, sandbox, browser *string
}

func countTrue(bs ...bool) int {
	n := 0
	for _, b := range bs {
		if b {
			n++
		}
	}
	return n
}

// apply starts from what is stored and changes only what was asked. A new
// provider leaves the old URL behind; --search-url, applied after, can give
// it one in the same command, as --sandbox-url and --browser-url do for a new
// sandbox or browser provider.
func (f *settingsFlags) apply(changed func(string) bool, cur *client.TeamSettings, k keys) client.TeamSettingsRequest {
	key := k.search
	req := client.TeamSettingsRequest{
		Model:              cur.Model,
		Improvement:        cur.Improvement,
		CompactionMessages: cur.CompactionMessages,
		Search: client.SearchSettingsRequest{
			Provider: cur.Search.Provider,
			URL:      cur.Search.URL,
			APIKey:   key,
		},
	}
	// The PUT is whole: a hub not sent back is a hub cleared.
	if cur.Hub != nil {
		name := cur.Hub.Name
		req.Hub = &name
	}

	switch {
	case f.noModel:
		req.Model = nil
	case changed("model") || changed("max-tokens") || changed("temperature"):
		var m client.ModelRef
		if cur.Model != nil {
			m = *cur.Model
		}
		if changed("model") {
			m.Name = f.model
		}
		if changed("max-tokens") {
			m.MaxTokens = f.maxTokens
		}
		if changed("temperature") {
			t := f.temperature
			m.Temperature = &t
		}
		req.Model = &m
	}

	if changed("search") && client.SearchProvider(f.search) != cur.Search.Provider {
		req.Search.Provider = client.SearchProvider(f.search)
		req.Search.URL = nil
	}
	if changed("search-url") {
		u := f.searchURL
		req.Search.URL = &u
	}
	if changed("improvement") {
		req.Improvement = f.improvement == "on"
	}
	if changed("compaction-messages") {
		req.CompactionMessages = f.compaction
	}
	// Sent only when given: left out, the brain keeps what is stored.
	if changed("compaction-tokens-min") {
		req.CompactionTokensMin = &f.tokensMin
	}
	if changed("compaction-tokens-max") {
		req.CompactionTokensMax = &f.tokensMax
	}
	switch {
	case f.noHub:
		req.Hub = nil
	case changed("hub"):
		name := strings.TrimSpace(f.hub)
		req.Hub = &name
	}
	// Sent only when given: left out, the brain keeps what is stored.
	if changed("sample-share") {
		req.ImprovementSampleShare = &f.sampleShare
	}
	if changed("daily-passes") {
		req.ImprovementDailyPasses = &f.dailyPasses
	}
	if changed("pass-tokens") {
		req.ImprovementPassTokens = &f.passTokens
	}
	if changed("daily-runs") {
		req.ImprovementDailyRuns = &f.dailyRuns
	}
	if changed("pass-minutes") {
		req.ImprovementPassMinutes = &f.passMinutes
	}
	f.applyEfficiency(changed, &req)
	f.applyReplay(changed, &req)
	f.applyMemory(changed, &req)
	req.Sandbox = f.applySandbox(changed, cur.Sandbox, k.sandbox)
	req.Browser = f.applyBrowser(changed, cur.Browser, k.browser)
	return req
}

// body is the request as JSON. The judge model is the one field with three
// states: left out keeps the stored one, null clears it, an object sets it,
// and a nil pointer cannot tell the first two apart, so it is written here.
func (f *settingsFlags) body(changed func(string) bool, cur *client.TeamSettings, req client.TeamSettingsRequest) ([]byte, error) {
	judge, err := f.judge(changed, cur)
	if err != nil {
		return nil, err
	}
	sandbox, err := f.sandboxBody(req.Sandbox)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		client.TeamSettingsRequest
		JudgeModel json.RawMessage `json:"judge_model,omitempty"`
		Sandbox    json.RawMessage `json:"sandbox,omitempty"`
	}{req, judge, sandbox})
}

// sandboxBody is the sandbox as JSON with its nulls written in, or nil to
// leave it out.
func (f *settingsFlags) sandboxBody(s *client.SandboxSettingsRequest) (json.RawMessage, error) {
	if s == nil {
		return nil, nil
	}
	raw, err := json.Marshal(s) //nolint:gosec // the key is sent to the brain, which is what this request is for
	if err != nil {
		return nil, err
	}
	nulls := f.sandboxNulls()
	if len(nulls) == 0 {
		return raw, nil
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for _, k := range nulls {
		m[k] = nil
	}
	return json.Marshal(m)
}

// judge is the judge_model to send, or nil to leave it out.
func (f *settingsFlags) judge(changed func(string) bool, cur *client.TeamSettings) (json.RawMessage, error) {
	switch {
	case f.noJudgeModel:
		return json.RawMessage("null"), nil
	case !changed("judge-model") && !changed("judge-max-tokens") && !changed("judge-temperature"):
		return nil, nil
	}

	m := client.ModelRef{MaxTokens: defaultJudgeMaxTokens}
	switch {
	case cur.JudgeModel != nil:
		m = *cur.JudgeModel
	case !changed("judge-model"):
		return nil, errors.New("no judge model is set — name one with --judge-model, " +
			"which the other judge flags then adjust")
	}
	if changed("judge-model") {
		m.Name = strings.TrimSpace(f.judgeModel)
	}
	if changed("judge-max-tokens") {
		m.MaxTokens = f.judgeMaxTokens
	}
	if changed("judge-temperature") {
		t := f.judgeTemperature
		m.Temperature = &t
	}
	return json.Marshal(m)
}

func (f *settingsFlags) applyBrowser(
	changed func(string) bool, cur client.BrowserSettings, key *string,
) *client.BrowserSettingsRequest {
	if !slices.ContainsFunc(browserFlags, changed) {
		return nil
	}
	b := client.BrowserSettingsRequest{Provider: cur.Provider, URL: cur.URL, APIKey: key}
	if changed("browser") && client.BrowserProvider(f.browser) != cur.Provider {
		b.Provider = client.BrowserProvider(f.browser)
		b.URL = nil
	}
	if changed("browser-url") {
		u := f.browserURL
		b.URL = &u
	}
	return &b
}

func (f *settingsFlags) applySandbox(
	changed func(string) bool, cur client.SandboxSettings, key *string,
) *client.SandboxSettingsRequest {
	if !slices.ContainsFunc(sandboxFlags, changed) {
		return nil
	}
	s := client.SandboxSettingsRequest{Provider: cur.Provider, URL: cur.URL, Template: cur.Template, APIKey: key}
	if changed("sandbox") && client.SandboxProvider(f.sandbox) != cur.Provider {
		s.Provider = client.SandboxProvider(f.sandbox)
		s.URL, s.Template = nil, nil
	}
	if changed("sandbox-url") {
		u := f.sandboxURL
		s.URL = &u
	}
	switch {
	case f.noE2BTemplate:
		s.Template = nil
	case changed("e2b-template"):
		t := strings.TrimSpace(f.e2bTemplate)
		s.Template = &t
	}
	if changed("keep-stopped-hours") {
		s.KeepHours = &f.keepHours
	}
	if changed("stop-idle-minutes") {
		s.IdleMinutes = &f.idleMinutes
	}
	if changed("workspace-memory-mb") {
		s.WorkspaceSize = &client.WorkspaceSize{MemoryMb: f.memoryMB, Cpus: f.cpus, DiskMb: f.diskMB}
	}
	if changed("room-image") {
		img := client.RoomImage(f.roomImage)
		s.RoomImage = &img
	}
	// A reference is always own's: checkRoomImage refuses it beside lite or
	// standard, so this never undoes the room image set above.
	if changed("own-image") {
		ref, own := strings.TrimSpace(f.ownImage), client.RoomImageOwn
		s.OwnImage, s.RoomImage = &ref, &own
	}
	return &s
}

// sandboxNulls are the sandbox fields a request sends as null, which the
// generated type would leave out: null is the provider's, or the
// deployment's, and left out keeps what is stored.
func (f *settingsFlags) sandboxNulls() []string {
	var out []string
	if f.noIdleMinutes {
		out = append(out, "idle_minutes")
	}
	if f.noSize {
		out = append(out, "workspace_size")
	}
	return out
}

func readKey(in io.Reader, what, hint string) (string, error) {
	raw, err := io.ReadAll(io.LimitReader(in, maxKeyBytes+1))
	if err != nil {
		return "", fmt.Errorf("read the %s from stdin: %w", what, err)
	}
	if len(raw) > maxKeyBytes {
		return "", fmt.Errorf("the %s on stdin is over %d bytes — is that the right pipe?", what, maxKeyBytes)
	}

	key := strings.TrimRight(string(raw), "\r\n")
	if strings.TrimSpace(key) == "" {
		return "", errors.New("nothing arrived on stdin — " + hint)
	}
	return key, nil
}

func printSettings(opts *cli.Options, s *client.TeamSettings) error {
	return opts.Out.Print(s, printer.Options{
		Table: func(table *printer.Table) {
			label, value, muted := opts.Styles.Label.Render, opts.Styles.Value.Render, opts.Styles.Muted.Render

			if s.Model == nil {
				table.Row(label("model"), muted("none — the built-in agents do not run"))
			} else {
				m := cli.Safe(s.Model.Name) + " · " + strconv.Itoa(int(s.Model.MaxTokens)) + " tokens"
				if s.Model.Temperature != nil {
					m += " · temperature " + strconv.FormatFloat(*s.Model.Temperature, 'g', -1, 64)
				}
				table.Row(label("model"), value(m))
			}

			table.Row(label("search"), value(string(s.Search.Provider)))
			if s.Search.URL != nil {
				table.Row(label("url"), value(cli.Safe(*s.Search.URL)))
			}
			key := "not set"
			if s.Search.KeySet {
				key = "set"
			}
			table.Row(label("key"), value(key))

			printSandbox(table, opts, s.Sandbox)
			printBrowser(table, opts, s.Browser)

			improvement := "off"
			if s.Improvement {
				improvement = "on"
			}
			table.Row(label("self-improvement"), value(improvement))
			if s.ImprovementSince != nil {
				table.Row(label("improving since"), value(s.ImprovementSince.Format("2006-01-02 15:04")))
			}
			printJudge(table, opts, s)
			table.Row(label("compaction"), value(compactionLine(s)))
			printMemory(table, opts, s)
			printHandovers(table, opts, s)
			if s.Hub == nil {
				table.Row(label("hub"), muted("orchestrator (built in)"))
			} else {
				table.Row(label("hub"), value(cli.Safe(s.Hub.Name)))
			}
		},
	})
}

// applyEfficiency sends the efficiency settings given; each left out keeps
// what is stored.
func (f *settingsFlags) applyEfficiency(changed func(string) bool, req *client.TeamSettingsRequest) {
	if changed("efficiency") {
		on := f.efficiency == "on"
		req.ImprovementEfficiency = &on
	}
	for _, v := range []struct {
		flag string
		from *int32
		to   **int32
	}{
		{"efficiency-runs", &f.effRuns, &req.ImprovementEfficiencyRuns},
		{"efficiency-days", &f.effDays, &req.ImprovementEfficiencyDays},
		{"efficiency-spread", &f.effSpread, &req.ImprovementEfficiencySpread},
		{"efficiency-mark-runs", &f.effMarkRuns, &req.ImprovementEfficiencyMarkRuns},
		{"efficiency-margin", &f.effMargin, &req.ImprovementEfficiencyMargin},
	} {
		if changed(v.flag) {
			*v.to = v.from
		}
	}
}

// applyMemory sends the memory settings given; each left out keeps what is
// stored.
func (f *settingsFlags) applyMemory(changed func(string) bool, req *client.TeamSettingsRequest) {
	if changed("memory") {
		on := f.memory == "on"
		req.Memory = &on
	}
	if changed("memory-user") {
		on := f.memoryUser == "on"
		req.MemoryUser = &on
	}
	if changed("memory-learn") {
		on := f.memoryLearn == "on"
		req.MemoryLearn = &on
	}
	for _, v := range []struct {
		flag string
		from *int32
		to   **int32
	}{
		{"memory-max-chars", &f.memoryMaxChars, &req.MemoryMaxChars},
		{"memory-always-bytes", &f.memoryAlwaysBytes, &req.MemoryAlwaysBytes},
		{"memory-max-per-owner", &f.memoryMaxPerOwner, &req.MemoryMaxPerOwner},
		{"max-handovers", &f.maxHandovers, &req.MaxHandovers},
	} {
		if changed(v.flag) {
			*v.to = v.from
		}
	}
	if changed("handovers") {
		on := f.handovers == "on"
		req.Handovers = &on
	}
}

// printMemory prints whether the team's agents remember, and its limits;
// nothing for a brain that predates memory.
func printMemory(table *printer.Table, opts *cli.Options, s *client.TeamSettings) {
	if s.Memory == nil {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render
	if !*s.Memory {
		table.Row(label("memory"), opts.Styles.Muted.Render("off"))
		if s.MemoryLearn != nil && *s.MemoryLearn {
			table.Row(label("learning"), value("on, but nothing is read while memory is off"))
		}
		return
	}
	n := func(p *int32) string {
		if p == nil {
			return "?"
		}
		return strconv.Itoa(int(*p))
	}
	people := "people's own on"
	if s.MemoryUser != nil && !*s.MemoryUser {
		people = "people's own off"
	}
	table.Row(label("memory"), value("on · "+people+" · "+n(s.MemoryMaxChars)+" characters a memory · "+
		n(s.MemoryAlwaysBytes)+" bytes always · "+n(s.MemoryMaxPerOwner)+" an owner"))
	if s.MemoryLearn == nil {
		return
	}
	learning := opts.Styles.Muted.Render("off")
	if *s.MemoryLearn {
		learning = value("on · reads conversations once they go quiet")
	}
	table.Row(label("learning"), learning)
}

// applyReplay sends the replay settings given; each left out keeps what is
// stored.
func (f *settingsFlags) applyReplay(changed func(string) bool, req *client.TeamSettingsRequest) {
	if changed("replay") {
		on := f.replay == "on"
		req.ImprovementReplay = &on
	}
	for _, v := range []struct {
		flag string
		from *int32
		to   **int32
	}{
		{"replay-runs", &f.replayRuns, &req.ImprovementReplayRuns},
		{"replay-tokens", &f.replayTokens, &req.ImprovementReplayTokens},
		{"replay-minutes", &f.replayMinutes, &req.ImprovementReplayMinutes},
		{"replay-daily", &f.replayDaily, &req.ImprovementReplayDaily},
	} {
		if changed(v.flag) {
			*v.to = v.from
		}
	}
}

// printReplay prints whether changes are tried on past runs first, and
// with what, nothing for a brain that predates it.
func printReplay(table *printer.Table, opts *cli.Options, s *client.TeamSettings) {
	if s.ImprovementReplay == nil {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render
	if !*s.ImprovementReplay {
		table.Row(label("try on past runs"), opts.Styles.Muted.Render("off"))
		return
	}
	n := func(p *int32) string {
		if p == nil {
			return "?"
		}
		return strconv.Itoa(int(*p))
	}
	table.Row(label("try on past runs"), value("on · "+n(s.ImprovementReplayRuns)+" past runs a change · "+
		n(s.ImprovementReplayTokens)+" tokens and "+n(s.ImprovementReplayMinutes)+" minutes a try · "+
		n(s.ImprovementReplayDaily)+" tries a day"))
}

// printEfficiency prints the efficiency pass and its numbers, nothing for a
// brain that predates it.
func printEfficiency(table *printer.Table, opts *cli.Options, s *client.TeamSettings) {
	if s.ImprovementEfficiency == nil {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render
	if !*s.ImprovementEfficiency {
		table.Row(label("efficiency pass"), opts.Styles.Muted.Render("off"))
		return
	}
	n := func(p *int32) string {
		if p == nil {
			return "?"
		}
		return strconv.Itoa(int(*p))
	}
	spread := "?"
	if p := s.ImprovementEfficiencySpread; p != nil {
		spread = strconv.FormatFloat(float64(*p)/100, 'g', -1, 64) + "×"
	}
	table.Row(label("efficiency pass"), value("on, weekly · "+n(s.ImprovementEfficiencyRuns)+" good runs in "+
		n(s.ImprovementEfficiencyDays)+" days · costliest "+spread+" the usual, or a waste mark in "+
		n(s.ImprovementEfficiencyMarkRuns)+" runs · "+strictWords(s.ImprovementEfficiencyMargin)))
}

// strictWords says how much sooner an efficiency change is flagged worse:
// by the margin, or "?" from a brain that sent none.
func strictWords(m *int32) string {
	switch {
	case m == nil:
		return "flagged worse ? bad runs sooner"
	case *m == 0:
		return "watched as strictly as any change"
	case *m == 1:
		return "flagged worse 1 bad run sooner"
	}
	return "flagged worse " + strconv.Itoa(int(*m)) + " bad runs sooner"
}

// printJudge prints nothing for a brain that predates the judge, which sends
// no share.
func printJudge(table *printer.Table, opts *cli.Options, s *client.TeamSettings) {
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render

	if s.ImprovementSampleShare == nil {
		return
	}
	if s.JudgeModel == nil {
		table.Row(label("judge model"), opts.Styles.Muted.Render("same as the team's model"))
	} else {
		m := cli.Safe(s.JudgeModel.Name) + " · " + strconv.Itoa(int(s.JudgeModel.MaxTokens)) + " tokens"
		if s.JudgeModel.Temperature != nil {
			m += " · temperature " + strconv.FormatFloat(*s.JudgeModel.Temperature, 'g', -1, 64)
		}
		table.Row(label("judge model"), value(m))
	}
	table.Row(label("sample share"), value(strconv.Itoa(int(*s.ImprovementSampleShare))+"%"))
	if s.ImprovementDailyPasses != nil {
		table.Row(label("daily passes"), value(strconv.Itoa(int(*s.ImprovementDailyPasses))+" at most"))
	}
	if s.ImprovementPassTokens != nil && s.ImprovementPassMinutes != nil {
		table.Row(label("pass budget"), value(strconv.Itoa(int(*s.ImprovementPassTokens))+" tokens a pass, "+
			strconv.Itoa(int(*s.ImprovementPassMinutes))+" minutes a try"))
	}
	if s.ImprovementDailyRuns != nil {
		table.Row(label("daily pass"), value("after "+strconv.Itoa(int(*s.ImprovementDailyRuns))+" judged runs since an agent's last pass"))
	}
	printEfficiency(table, opts, s)
	printReplay(table, opts, s)
}

// printSandbox prints nothing for a brain that predates sandboxes, which
// sends none, rather than a blank provider with a key "not set".
func printSandbox(table *printer.Table, opts *cli.Options, s client.SandboxSettings) {
	if s.Provider == "" {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render

	table.Row(label("sandbox"), value(string(s.Provider)))
	if s.URL != nil {
		table.Row(label("sandbox url"), value(cli.Safe(*s.URL)))
	}
	if s.Provider == client.SandboxProviderE2B {
		if s.Template != nil {
			table.Row(label("e2b template"), value(cli.Safe(*s.Template)))
		} else {
			table.Row(label("e2b template"), templateBuild(opts, s.TemplateBuild))
		}
	}
	if s.Provider != client.SandboxProviderNone {
		key := "not set"
		if s.KeySet {
			key = "set"
		}
		table.Row(label("sandbox key"), value(key))
		table.Row(label("room image"), value(string(s.RoomImage)))
		if s.OwnImage != nil {
			table.Row(label("own image"), value(cli.Safe(*s.OwnImage)))
		}
		printWorkspaceLife(table, opts, s)
	}
}

// printWorkspaceLife is a workspace's size and when it stops and is cleared.
func printWorkspaceLife(table *printer.Table, opts *cli.Options, s client.SandboxSettings) {
	label, value, muted := opts.Styles.Label.Render, opts.Styles.Value.Render, opts.Styles.Muted.Render
	if z := s.WorkspaceSize; z != nil {
		table.Row(label("workspace size"), value(fmt.Sprintf("%d MB · %d CPU · %d MB disk", z.MemoryMb, z.Cpus, z.DiskMb)))
	} else {
		table.Row(label("workspace size"), muted("the provider's"))
	}
	if s.IdleMinutes != nil {
		table.Row(label("stop when idle"), value(fmt.Sprintf("after %d min", *s.IdleMinutes)))
	} else {
		table.Row(label("stop when idle"), muted("the deployment's"))
	}
	if s.KeepHours != nil {
		table.Row(label("keep stopped"), value(fmt.Sprintf("%d h", *s.KeepHours)))
	}
}

// templateBuild is the template the brain builds in an E2B team's account,
// and how far its build is.
func templateBuild(opts *cli.Options, b *client.SandboxTemplateBuild) string {
	if b == nil {
		return opts.Styles.Muted.Render("built by the brain when the first room starts")
	}
	name := opts.Styles.Value.Render(cli.Safe(b.Name))
	switch b.Status {
	case client.SandboxTemplateBuildStatusReady:
		return name + opts.Styles.Muted.Render(" (built)")
	case client.SandboxTemplateBuildStatusFailed:
		// A null reason is generated as "", so it is said rather than left blank.
		reason := "no reason given"
		if b.Error != "" {
			reason = cli.Safe(b.Error)
		}
		return name + opts.Styles.Muted.Render(" (failed: "+reason+"; retried in ten minutes, or on a save)")
	case client.SandboxTemplateBuildStatusBuilding:
		return name + opts.Styles.Muted.Render(" (building, a few minutes)")
	default:
		return name + opts.Styles.Muted.Render(" (building, a few minutes)")
	}
}

// printBrowser prints nothing for a brain that predates browsers, as
// printSandbox does for sandboxes.
func printBrowser(table *printer.Table, opts *cli.Options, b client.BrowserSettings) {
	if b.Provider == "" {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render

	table.Row(label("browser"), value(string(b.Provider)))
	if b.URL != nil {
		table.Row(label("browser url"), value(cli.Safe(*b.URL)))
	}
	if b.Provider != client.BrowserProviderNone {
		key := "not set"
		if b.KeySet {
			key = "set"
		}
		table.Row(label("browser key"), value(key))
	}
}

// compactionLine is when a run compacts, as a person reads it: "100 messages,
// or 50,000 to 60,000 tokens", the token line being a tenth of the run's
// budget held between the two.
func compactionLine(s *client.TeamSettings) string {
	line := strconv.Itoa(int(s.CompactionMessages)) + " messages, or "
	if s.CompactionTokensMin == s.CompactionTokensMax {
		return line + cli.Grouped(int64(s.CompactionTokensMax)) + " tokens"
	}
	return line + cli.Grouped(int64(s.CompactionTokensMin)) + " to " +
		cli.Grouped(int64(s.CompactionTokensMax)) + " tokens, a tenth of the run's budget"
}

// printHandovers prints whether the team's agents hand work to each other,
// and how many times a chain; nothing for a brain that predates hand-overs.
func printHandovers(table *printer.Table, opts *cli.Options, s *client.TeamSettings) {
	if s.Handovers == nil {
		return
	}
	label, value := opts.Styles.Label.Render, opts.Styles.Value.Render
	if !*s.Handovers {
		table.Row(label("hand-overs"), opts.Styles.Muted.Render("off: a tag is a mention"))
		return
	}
	most := "?"
	if s.MaxHandovers != nil {
		most = strconv.Itoa(int(*s.MaxHandovers))
	}
	table.Row(label("hand-overs"), value("on · "+most+" per chain"))
}
