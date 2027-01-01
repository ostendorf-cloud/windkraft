// SPDX-License-Identifier: Elastic-2.0

package agent_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"
)

func TestClaudeCommand(t *testing.T) {
	t.Parallel()
	id := uuid.NewString()
	c := agent.Claude{Binary: "claude"}
	const noAttribution = `{"attribution":{"commit":"","pr":""}}`
	tests := []struct {
		name string
		spec agent.Spec
		want []string
	}{
		{
			name: "first run",
			spec: agent.Spec{Model: "sonnet", SessionID: id},
			want: []string{"--model", "sonnet", "--permission-mode", "bypassPermissions", "--session-id", id, "--settings", noAttribution, "--", agent.Prompt},
		},
		{
			// No --add-dir: it brings a dialog at every start, and the mode reads the directory anyway.
			name: "further directories are not passed",
			spec: agent.Spec{Model: "sonnet", SessionID: id, AddDirs: []string{"/work/tasks/t/readonly", "/work/skills/abc"}},
			want: []string{"--model", "sonnet", "--permission-mode", "bypassPermissions", "--session-id", id, "--settings", noAttribution, "--", agent.Prompt},
		},
		{
			name: "the default model passes no --model",
			spec: agent.Spec{SessionID: id},
			want: []string{"--permission-mode", "bypassPermissions", "--session-id", id, "--settings", noAttribution, "--", agent.Prompt},
		},
		{
			name: "resume",
			spec: agent.Spec{Model: "opus", SessionID: id, Resume: true},
			want: []string{"--model", "opus", "--permission-mode", "bypassPermissions", "--resume", id, "--settings", noAttribution, "--", agent.ResumePrompt},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cmd, err := c.Command(tt.spec)
			if err != nil {
				t.Fatal(err)
			}
			if cmd.Path != "claude" || !slices.Equal(cmd.Args, tt.want) {
				t.Fatalf("got %q %q", cmd.Path, cmd.Args)
			}
		})
	}
	if _, err := c.Command(agent.Spec{Model: "x", SessionID: "not-a-uuid"}); err == nil {
		t.Fatal("a session ID that is no UUID must be refused")
	}
}

func TestClaudeProbe(t *testing.T) {
	t.Parallel()
	if err := (agent.Claude{Binary: "windkraft-no-such-program"}).Probe(); err == nil {
		t.Fatal("missing program not reported")
	}
}

func TestDetectUsageLimit(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	berlin3pm := time.Date(2026, 12, 17, 14, 0, 0, 0, time.UTC) // 15:00 CET
	epoch := time.Unix(1781690000, 0).UTC()
	tests := []struct {
		name  string
		out   string
		hit   bool
		until *time.Time
	}{
		{"no limit", "all good\r\nwrote the result\r\n", false, nil},
		{"empty", "", false, nil},
		{"old format with epoch", "working\r\nClaude AI usage limit reached|1781690000\r\n", true, &epoch},
		{"session limit with zone", "5-hour limit reached ∙ resets 3pm (Europe/Berlin)", true, &berlin3pm},
		{"hit your limit", "You've hit your limit · resets 3pm (Europe/Berlin)\r\n", true, &berlin3pm},
		{"typographic apostrophe", "You’ve hit your weekly limit · resets 3pm (UTC)", true, ptr(time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC))},
		{"with a date", "weekly limit reached ∙ resets dec 18, 9am (UTC)", true, ptr(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))},
		{"inside a box", "│ You've hit your limit · resets 3pm (UTC) │", true, ptr(time.Date(2026, 12, 17, 15, 0, 0, 0, time.UTC))},
		{"color codes and cursor moves", "\x1b[31mClaude\x1b[0m usage\x1b[1Climit\x1b[1Creached. Your limit will reset at 3:30pm (UTC).\x1b[0m", true, ptr(time.Date(2026, 12, 17, 15, 30, 0, 0, time.UTC))},
		{"time already passed rolls to the next day", "session limit reached ∙ resets 9am (UTC)", true, ptr(time.Date(2026, 12, 18, 9, 0, 0, 0, time.UTC))},
		{"zone missing uses the zone of the clock", "session limit reached ∙ resets 11am", true, ptr(time.Date(2026, 12, 17, 11, 0, 0, 0, time.UTC))},

		// Negative: the phrase inside ordinary output.
		{"phrase without reset part", "Claude usage limit reached. Try again later.", false, nil},
		{"phrase far above the tail", "session limit reached ∙ resets 3pm (UTC)\r\n" + strings.Repeat("line of output\r\n", 200), false, nil},
		{"prose about limits", "I added a rate limit to the handler", false, nil},
		{"in a diff", "+\t\treturn errors.New(\"usage limit reached|1781690000\")\r\n-\t// you've hit your limit · resets 3pm (UTC)\r\n", false, nil},
		{"diff line with the whole message", "+ Claude AI usage limit reached|1781690000\r\n", false, nil},
		{"quoted question", "Did you see \"5-hour limit reached ∙ resets 3pm (UTC)\" in the log?\r\n", false, nil},
		{"quoted in a sentence", "The CLI prints: session limit reached ∙ resets 3pm (UTC) when it stops.\r\n", false, nil},
		{"markdown quote", "> You've hit your limit · resets 3pm (UTC)\r\n", false, nil},
		{"test source", "assert out == \"you've hit your limit · resets 3pm (utc)\"\r\n", false, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.DetectUsageLimit([]byte(tt.out), now)
			if got.Hit != tt.hit {
				t.Fatalf("Hit = %v, want %v", got.Hit, tt.hit)
			}
			switch {
			case tt.until == nil && got.Until != nil:
				t.Fatalf("Until = %v, want none", got.Until)
			case tt.until != nil && (got.Until == nil || !got.Until.Equal(*tt.until)):
				t.Fatalf("Until = %v, want %v", got.Until, tt.until)
			}
		})
	}
}

func ptr[T any](v T) *T { return &v }

// The screens are the ones Claude Code 2.1.345 drew in a pseudo terminal: words placed
// with "ESC [ n G" instead of spaces.
const (
	// The trust dialogs of Claude Code 2.1.354, seen on 2026-12-21.
	trustFolderScreen = "\x1b[2GTrust\x1b[8Gthis\x1b[13Gfolder?\r\r\n\r\r\n\x1b[2G/tmp/x\r\r\n\r\r\n" +
		"\x1b[2GFiles here can run code without asking.   Learn more: https://code.claude.com/docs/en/permissions\r\r\n\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gtrust\x1b[18Gthis\x1b[23Gfolder\r\r\n\r\r\n" +
		"\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	trustWorktreesScreen = "\x1b[2GTrust every worktree listed in this folder, now or later?\r\r\n\r\r\n\x1b[2G/work/repos/o__r\r\r\n" +
		"\x1b[2GOpened from /work/tasks/t/wt\r\r\n\r\r\n" +
		"\x1b[2GFiles here can run code without asking.   Learn more: https://code.claude.com/docs/en/permissions\r\r\n\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10Gtrust\x1b[16Gevery\x1b[22Glisted\x1b[29Gworktree\r\r\n\r\r\n" +
		"\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	trustScreen = "\x1b[38;2;255;193;7m\x1b[1mAccessing\x1b[12Gworkspace:\x1b[22m\x1b[39m\r\r\n\r\r\n\x1b[2G/tmp/x\r\r\n\r\r\n" +
		"\x1b[2GQuick\x1b[8Gsafety\x1b[15Gcheck:\x1b[22GIs\x1b[25Gthis\x1b[30Ga\x1b[32Gproject\x1b[40Gyou\x1b[44Gcreated\x1b[52Gor\x1b[55Gone\x1b[59Gyou\x1b[63Gtrust?\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gtrust\x1b[18Gthis\x1b[23Gfolder\r\r\n\r\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	// The words of the dialog as Claude Code 2.1 drew them on 2026-12-21. The confirm hint below
	// it was not captured, so one screen carries the usual hint and one another wording.
	addDirBody = "\x1b[2GAdding\x1b[9Ga\x1b[11Gnew\x1b[15Gdirectory:\r\r\n\r\r\n\x1b[2G/var/lib/runner/skills/abc\r\r\n\r\r\n" +
		"\x1b[2GThis\x1b[7Gsession\x1b[15Ghasn't\x1b[22Gworked\x1b[29Ghere\x1b[34Gbefore.\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10Gadd\x1b[14Git\r\r\n\r\r\n"
	addDirScreen = addDirBody + "\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	// The dialog for a directory that belongs to a git repository, as Claude Code 2.1.345 drew it
	// on 2026-12-21 for a worktree of a bare repository: two more sentences, a long path that
	// wraps and the security text, so the first line stands more than fifteen rows above the end.
	addDirRepoScreen = "\x1b[2GAdding\x1b[9Ga\x1b[11Gnew\x1b[15Gdirectory:\r\r\n\r\r\n" +
		"\x1b[2G/var/lib/windkraft-runner/work/skills/checkouts/\r\r\n\x1b[2G2d0e66fb3dfafd3e16f81fdf1e38d2d002320472\r\r\n\r\r\n" +
		"\x1b[2GThis\x1b[7Gdirectory\x1b[17Gis\x1b[20Gpart\x1b[25Gof\x1b[28Gthe\x1b[32Grepository\x1b[43Gat\r\r\n" +
		"\x1b[2G/var/lib/windkraft-runner/work/skills/mirror.git.\r\r\n" +
		"\x1b[2GTrusting\x1b[11Git\x1b[14Gtrusts\x1b[21Gthat\x1b[26Gwhole\x1b[32Grepository,\r\r\n" +
		"\x1b[2Gincluding\x1b[12Gits\x1b[16Gother\x1b[22Gworktrees\x1b[32Gand\x1b[36Gsubdirectories.\r\r\n\r\r\n" +
		"\x1b[2GThis\x1b[7Gsession\x1b[15Ghasn't\x1b[22Gworked\x1b[29Ghere\x1b[34Gbefore.\r\r\n" +
		"\x1b[2GIs\x1b[5Gthis\x1b[10Ga\x1b[12Gdirectory\x1b[22Gyou\x1b[26Gcreated\x1b[34Gor\x1b[37Gone\x1b[41Gyou\x1b[45Gtrust?\r\r\n\r\r\n" +
		"\x1b[2GClaude\x1b[9GCode'll\x1b[17Gbe\x1b[20Gable\x1b[25Gto\x1b[28Gread,\x1b[34Gedit,\x1b[40Gand\x1b[44Gexecute\x1b[52Gfiles\x1b[58Ghere.\r\r\n" +
		"\x1b[2GIts\x1b[6Gskills,\x1b[14Gcommands,\x1b[24Gand\x1b[28Gagents\x1b[35Gload\x1b[40Gand\x1b[44Gcan\x1b[48Grun.\r\r\n\r\r\n" +
		"\x1b[2GYour\x1b[7Ganswer\x1b[14Gholds\x1b[20Gfor\x1b[24Gthis\x1b[29Gsession.\r\r\n\r\r\n\x1b[2GSecurity\x1b[11Gguide\r\r\n\r\r\n" +
		"\x1b[2G\x1b[36m❯\x1b[39m No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10Gadd\x1b[14Git\r\r\n\r\r\n" +
		"\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	addDirOtherHint = addDirBody + "\x1b[2Gpress\x1b[8Genter\x1b[14Gto\x1b[17Gconfirm\x1b[25Gor\x1b[28Gesc\x1b[32Gto\x1b[35Gcancel\x1b[42Gthe\x1b[46Gstart"
	bypassScreen    = "\x1b[2GWARNING:\x1b[10GClaude\x1b[17GCode\x1b[22Grunning\x1b[30Gin\x1b[33GBypass\x1b[40GPermissions\x1b[52Gmode\r\r\n" +
		"\x1b[2G❯ No,\x1b[8Gexit\r\r\n\x1b[5GYes,\x1b[10GI\x1b[12Gaccept\r\r\n\x1b[2Genter\x1b[8Gto\x1b[11Gconfirm\x1b[19G·\x1b[21Gesc\x1b[25Gto\x1b[28Gcancel"
	// The welcome line and the theme picker of a fresh config.
	welcomeBanner = "\x1b[2GWelcome\x1b[10Gto\x1b[13GClaude\x1b[20GCode\x1b[25Gv2.1.345\r\r\n"
	themeScreen   = "\x1b[2GLet's\x1b[8Gget\x1b[12Gstarted.\r\r\n\r\r\n\x1b[2G\x1b[1mChoose\x1b[9Gthe\x1b[13Gtext\x1b[18Gstyle\x1b[24Gthat\x1b[29Glooks\x1b[35Gbest\x1b[40Gwith\x1b[45Gyour\x1b[50Gterminal\x1b[22m\r\r\n" +
		"\x1b[2G\x1b[38;5;246mTo\x1b[5Gchange\x1b[12Gthis\x1b[17Glater,\x1b[24Grun\x1b[28G/theme\x1b[39m\r\r\n\r\r\n\x1b[2G\x1b[38;5;153m❯\x1b[4G\x1b[38;5;114m✔\x1b[6G\x1b[38;5;153mAuto\x1b[11G(match\x1b[18Gterminal)\x1b[39m\r\r\n" +
		"\x1b[6GDark\x1b[11Gmode\r\r\n\x1b[6GLight\x1b[12Gmode\r\r\n\r\r\n\x1b[2G\x1b[38;5;246m Syntax\x1b[10Gtheme:\x1b[17GMonokai\x1b[25GExtended\x1b[34G(ctrl+t\x1b[42Gto\x1b[45Gdisable)\x1b[39m\r\r\n"
	loginScreen = "\x1b[1CClaude Code can be used with your Claude subscription or billed based on API usage through your Console account.\r\x1b[1C\x1b[2B\x1b[22mSelect login method:\x1b[K\r\x1b[1C\x1b[1B\x1b[K\r" +
		"\x1b[1C\x1b[1B\x1b[38;5;153m❯\x1b[4G\x1b[38;5;246m1. \x1b[38;5;153mClaude account with subscription · \x1b[38;5;246mIndividual, Team, or Enterprise\r" +
		"\x1b[1C\x1b[1B\x1b[39m \x1b[4G\x1b[38;5;246m2. \x1b[39mAnthropic Console account\x1b[33G·\x1b[35G\x1b[38;5;246mAPI usage billing\r\x1b[3C\x1b[1B3. \x1b[39m3\x1b[9Gd-party\x1b[17Gplatform\r"
	notLoggedInScreen = workingScreen + "\x1b[2GNot\x1b[6Glogged\x1b[13Gin\x1b[16G·\x1b[18Grun\x1b[22G/login\r\n"
	workingScreen     = "\x1b[2GClaude\x1b[9GCode\r\n\x1b[2Gv2.1.345\r\n\x1b[2G⏵⏵ bypass\x1b[12Gpermissions\x1b[24Gon\r\n"
)

const notLoggedIn = "Claude Code is not logged in: log in once as the user of the runner"

func TestClaudeStartup(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		screen  string
		dialog  string
		working bool
		blocked string
	}{
		{"theme picker", themeScreen, "theme", false, ""},
		{"theme picker under the welcome banner", welcomeBanner + themeScreen, "theme", false, ""},
		{"theme picker with its preview below", themeScreen + strings.Repeat("\x1b[6GDark\x1b[11Gmode\r\r\n", 8) + "\x1b[2G 2 -  console.log(\"Hello\");\r\n\x1b[2G Syntax theme: Monokai\r\n", "theme", false, ""},
		{"welcome banner alone", welcomeBanner, "", false, ""},
		{"login screen", welcomeBanner + themeScreen + "\x1b[2J" + loginScreen, "", false, notLoggedIn},
		{"not logged in footer", notLoggedInScreen, "", false, notLoggedIn},
		{"login prompt after answered dialogs", trustScreen + bypassScreen + notLoggedInScreen, "", false, notLoggedIn},
		{"nothing yet", "\x1b[?25l\x1b[?2004h", "", false, ""},
		{"trust dialog", trustScreen, "workspace trust", false, ""},
		{"trust dialog since 2.1.353", trustFolderScreen, "workspace trust", false, ""},
		{"trust dialog for the worktrees of a repository", trustWorktreesScreen, "workspace trust", false, ""},
		{"bypass dialog after the newer trust dialog", trustFolderScreen + bypassScreen, "bypass permissions", false, ""},
		{"working after the newer trust dialog", trustWorktreesScreen + workingScreen, "", true, ""},
		{"bypass dialog", bypassScreen, "bypass permissions", false, ""},
		{"add directory dialog", addDirScreen, "add directory /var/lib/runner/skills/abc", false, ""},
		{"add directory dialog with another hint", addDirOtherHint, "add directory /var/lib/runner/skills/abc", false, ""},
		{"add directory dialog after the trust dialog", trustScreen + "\x1b[2J" + addDirScreen, "add directory /var/lib/runner/skills/abc", false, ""},
		{"working after the add directory dialog", addDirScreen + workingScreen, "", true, ""},
		{"add directory dialog of a directory in a git repository, taller than the last rows", addDirRepoScreen, "add directory /var/lib/windkraft-runner/work/skills/checkouts/ 2d0e66fb3dfafd3e16f81fdf1e38d2d002320472", false, ""},
		{"working after the tall add directory dialog", addDirRepoScreen + workingScreen, "", true, ""},
		{"working session", workingScreen, "", true, ""},
		{"working after a dialog", trustScreen + workingScreen, "", true, ""},
		{"unknown prompt", "\x1b[2GDo you want to proceed?\r\n\x1b[2G❯ 1. Yes\r\n\x1b[2Genter to confirm · esc to cancel", "", false, "Do you want to proceed?"},
		{"yes no prompt", "Overwrite the file? (y/n)", "", false, "Overwrite the file? (y/n)"},
		{"a dialog far above later output", trustScreen + strings.Repeat("compiling a file\r\n", 20), "", false, ""},
		{"a dialog above a working screen of many rows", bypassScreen + strings.Repeat("a row\r\n", 14) + workingScreen, "", true, ""},
		{"erased dialog", trustScreen + "\x1b[H\x1b[2J", "", false, ""},
		{"dialog erased below the cursor", bypassScreen + "\x1b[J", "", false, ""},
		{"dialog erased line by line", trustScreen + strings.Repeat("\x1b[2K\x1b[1A", 6), "", false, ""},
		{"dialog drawn after an erase", "\x1b[2J" + trustScreen, "workspace trust", false, ""},
		{"erase to the end of a line inside a dialog", strings.ReplaceAll(trustScreen, "\r\r\n", "\x1b[K\r\r\n"), "workspace trust", false, ""},
		{"ordinary output", "building the project\r\nall tests passed\r\n", "", false, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := agent.Claude{}.Startup([]byte(tt.screen))
			if got.Dialog != tt.dialog || got.Working != tt.working || got.Blocked != tt.blocked {
				t.Fatalf("got %+v", got)
			}
			if tt.dialog != "" {
				if tt.dialog == "theme" {
					// "Auto" is preselected: Enter alone.
					if len(got.Keys) != 1 || string(got.Keys[0].Keys) != "\r" {
						t.Fatalf("keys %q", got.Keys)
					}
					return
				}
				// One step down selects "yes", then Enter confirms.
				if len(got.Keys) != 2 || string(got.Keys[0].Keys) != "\x1b[B" || string(got.Keys[1].Keys) != "\r" {
					t.Fatalf("keys %q", got.Keys)
				}
			}
		})
	}
}

func TestClaudeTelemetryEnv(t *testing.T) {
	t.Parallel()
	got := agent.Claude{}.TelemetryEnv("http://127.0.0.1:4318/tok/v1/logs")
	want := []string{
		"CLAUDE_CODE_ENABLE_TELEMETRY=1",
		"OTEL_LOGS_EXPORTER=otlp",
		"OTEL_EXPORTER_OTLP_LOGS_PROTOCOL=http/protobuf",
		"OTEL_EXPORTER_OTLP_LOGS_ENDPOINT=http://127.0.0.1:4318/tok/v1/logs",
		"OTEL_LOGS_EXPORT_INTERVAL=1000",
		"OTEL_METRICS_EXPORTER=none",
		"OTEL_TRACES_EXPORTER=none",
		"OTEL_LOG_TOOL_DETAILS=1",
	}
	if !slices.Equal(got, want) {
		t.Errorf("TelemetryEnv = %v, want %v", got, want)
	}
	for _, kv := range got {
		for _, forbidden := range []string{
			"OTEL_LOG_USER_PROMPTS", "OTEL_LOG_ASSISTANT_RESPONSES", "OTEL_LOG_SYSTEM_PROMPTS",
			"OTEL_LOG_TOOL_CONTENT", "OTEL_LOG_RAW_API_BODIES",
		} {
			if strings.HasPrefix(kv, forbidden) {
				t.Errorf("%q would export prompts, answers or contents", kv)
			}
		}
	}
}

func TestNativeOutputLimit(t *testing.T) {
	t.Parallel()
	for _, resume := range []bool{false, true} {
		spec := agent.Spec{CommandOutputChars: 4003, Resume: resume, AgentSessionID: uuid.NewString(), SessionID: uuid.NewString()}
		c, err := (agent.Codex{}).HeadlessCommand(spec)
		if err != nil || !slices.Contains(c.Args, "tool_output_token_limit=1000") {
			t.Fatalf("Codex resume %v: %v %v", resume, c.Args, err)
		}
		c, err = (agent.Claude{}).Command(spec)
		if err != nil || !strings.Contains(strings.Join(c.Args, " "), `"bashOutputMaxChars":4003`) {
			t.Fatalf("Claude resume %v: %v %v", resume, c.Args, err)
		}
	}
}

func TestStartupCutsAtCharacters(t *testing.T) {
	t.Parallel()
	prefix := strings.Repeat("a", 199)
	screen := []byte(prefix + "界\nEnter to confirm")
	for name, start := range map[string]func([]byte) agent.Startup{"Claude": agent.Claude{}.Startup, "OpenCode": agent.OpenCode{}.Startup} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := start(screen).Blocked; got != prefix {
				t.Errorf("got %q", got)
			}
		})
	}
}
