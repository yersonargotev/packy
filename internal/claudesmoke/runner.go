// Package claudesmoke proves packaged Packy inspection and explicit activation
// from a selected Catalog Snapshot against Claude Code without allowing either
// program to see operator workstation state.
package claudesmoke

import (
	"bytes"
	"context"
	"crypto/sha1"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yersonargotev/packy/internal/cataloglayout"
	"github.com/yersonargotev/packy/internal/catalogstore"
)

const ExactFloor = "2.1.203"
const sensitiveFixtureValue = "PACKY_SMOKE_SECRET_7f6e5d4c3b2a"
const syntheticSourceRef = "packy-smoke-proved-source"

// activationResultLine is the Lifecycle summary line that ends a verified
// activation of the representative Pack; the PTY transcript ends lines in CRLF.
var activationResultLine = regexp.MustCompile(`(?m)^Activated addy \S+ on claude: \d+ projections verified\r?$`)

type Config struct {
	Packy, SourceRepo, SourceRef, ClaudeSelector, EvidencePath, NPM string
}

type CommandEvidence struct {
	Name     string   `json:"name"`
	Args     []string `json:"args"`
	ExitCode int      `json:"exit_code"`
	Stdout   string   `json:"stdout,omitempty"`
	Stderr   string   `json:"stderr,omitempty"`
}
type phaseKind uint8

const (
	phaseClaudeVersion phaseKind = iota
	phasePackyVersion
	phaseDoctor
	phasePackList
	phasePackShow
	phaseActivationPreview
	phaseActivationApply
	phasePackStatus
)

type smokePhase struct {
	Kind             phaseKind
	Argv             []string
	InteractiveInput string
}
type workstationFixture struct {
	InstructionPath, MCPPath, SharedSkillPath string
	Instruction, MCP, SharedSkill             []byte
	Sensitive                                 string
}
type smokeContext struct {
	EvidencePath, Sandbox                           string
	Env                                             []string
	Packy, ClaudeInterposer, ClaudeLog, ExternalLog string
	SourceCheckout                                  string
	Workstation                                     workstationFixture
}

type sandboxLayout struct {
	Root, Home, Config, Cache, Data, Temp, StubBin, Homebrew, NPM, InstalledSource, Work, Acquisition, SourceRepository string
}

func newSandboxLayout(root string) sandboxLayout {
	return sandboxLayout{Root: root, Home: filepath.Join(root, "home"), Config: filepath.Join(root, "config"), Cache: filepath.Join(root, "cache"), Data: filepath.Join(root, "data"), Temp: filepath.Join(root, "tmp"), StubBin: filepath.Join(root, "stub-bin"), Homebrew: filepath.Join(root, "homebrew"), NPM: filepath.Join(root, "npm"), InstalledSource: filepath.Join(root, "installed-source"), Work: filepath.Join(root, "work"), Acquisition: filepath.Join(root, "acquisition"), SourceRepository: filepath.Join(root, "source-repository")}
}
func (l sandboxLayout) writableDirectories() []string {
	return []string{l.Home, l.Config, l.Cache, l.Data, l.Temp, l.StubBin, filepath.Join(l.Homebrew, "bin"), l.NPM, l.InstalledSource, l.Work, filepath.Join(l.Acquisition, "home"), filepath.Join(l.Acquisition, "config"), filepath.Join(l.Acquisition, "cache"), filepath.Join(l.Acquisition, "tmp")}
}
func (l sandboxLayout) valid() bool {
	if !filepath.IsAbs(l.Root) {
		return false
	}
	for _, p := range append(l.writableDirectories(), l.SourceRepository) {
		if !pathWithin(l.Root, p) {
			return false
		}
	}
	return true
}

type FileEvidence struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256,omitempty"`
	Mode   uint32 `json:"mode"`
	Size   int64  `json:"size"`
}
type SafetyEvidence struct {
	DisposableSandbox               bool `json:"disposable_sandbox"`
	AllowlistEnvironment            bool `json:"allowlist_environment"`
	CredentialsScrubbed             bool `json:"credentials_scrubbed"`
	CommandAllowlist                bool `json:"command_allowlist"`
	CheckoutUnchanged               bool `json:"checkout_unchanged"`
	ConfiguredWritableRootsConfined bool `json:"configured_writable_roots_confined"`
	EvidencePathOutsideSandbox      bool `json:"evidence_path_outside_sandbox"`
	NoInteractiveClaude             bool `json:"no_interactive_claude"`
	WriteBoundaryEnforced           bool `json:"write_boundary_enforced"`
}
type AssertionEvidence struct {
	CatalogSnapshotSelected                      bool `json:"catalog_snapshot_selected"`
	DoctorReportedCoreHealthy                    bool `json:"doctor_reported_core_healthy"`
	ClaudeInstructionPreserved                   bool `json:"claude_instruction_preserved"`
	ClaudeMCPPreserved                           bool `json:"claude_mcp_preserved"`
	SharedSkillSentinelPreserved                 bool `json:"shared_skill_sentinel_preserved"`
	PreActivationInspectionCausedNoSurfaceChange bool `json:"pre_activation_inspection_caused_no_surface_change"`
	ActivationPreviewCausedNoChange              bool `json:"activation_preview_caused_no_change"`
	RepresentativePackActivated                  bool `json:"representative_pack_activated"`
	ReadinessInspectedSeparately                 bool `json:"readiness_inspected_separately"`
	NoActivationStateBeforeExplicitActivation    bool `json:"no_activation_state_before_explicit_activation"`
	NoClaudeMutationOperations                   bool `json:"no_claude_mutation_operations"`
	EngramStubProtocolVerified                   bool `json:"engram_stub_protocol_verified"`
	SensitiveFixtureRedacted                     bool `json:"sensitive_fixture_redacted"`
}
type Evidence struct {
	SchemaVersion          int                          `json:"schema_version"`
	PackyVersion           string                       `json:"packy_version"`
	PackyRef               string                       `json:"packy_ref"`
	PackySHA               string                       `json:"packy_sha"`
	InstalledSourceSHA     string                       `json:"installed_source_sha"`
	OS                     string                       `json:"os"`
	Arch                   string                       `json:"arch"`
	RequestedClaudeVersion string                       `json:"requested_claude_version"`
	ResolvedClaudeVersion  string                       `json:"resolved_claude_version"`
	ClaudeIntegrity        string                       `json:"claude_npm_integrity"`
	ClaudeDigest           string                       `json:"claude_executable_sha256"`
	Sandbox                string                       `json:"sandbox"`
	Commands               []CommandEvidence            `json:"commands"`
	Before                 []FileEvidence               `json:"before"`
	After                  []FileEvidence               `json:"after"`
	Safety                 SafetyEvidence               `json:"safety"`
	Assertions             AssertionEvidence            `json:"assertions"`
	Qualification          AddyQualificationObservation `json:"qualification_observation,omitempty"`
}

func ResolveSelector(selector, npmOutput string) (version, integrity string, err error) {
	selector = strings.TrimSpace(selector)
	if selector != ExactFloor && selector != "stable" {
		return "", "", fmt.Errorf("Claude selector must be %q or stable", ExactFloor)
	}
	var metadata map[string]json.RawMessage
	if err := json.Unmarshal([]byte(npmOutput), &metadata); err != nil {
		var plain string
		if e := json.Unmarshal([]byte(npmOutput), &plain); e != nil {
			return "", "", fmt.Errorf("parse npm metadata: %w", err)
		}
		metadata = map[string]json.RawMessage{"version": json.RawMessage(strconv.Quote(plain))}
	}
	_ = json.Unmarshal(metadata["version"], &version)
	_ = json.Unmarshal(metadata["dist.integrity"], &integrity)
	if integrity == "" {
		_ = json.Unmarshal(metadata["integrity"], &integrity)
	}
	if version == "" {
		return "", "", errors.New("npm metadata omitted Claude version")
	}
	if selector == ExactFloor && version != ExactFloor {
		return "", "", fmt.Errorf("exact Claude version resolved to %q", version)
	}
	if integrity == "" {
		return "", "", errors.New("npm metadata omitted dist.integrity")
	}
	return version, integrity, nil
}

func Run(ctx context.Context, cfg Config) (Evidence, error) {
	if cfg.Packy == "" || cfg.SourceRepo == "" || cfg.SourceRef == "" || cfg.EvidencePath == "" {
		return Evidence{}, errors.New("packy, source repo/ref, and evidence path are required")
	}
	if cfg.NPM == "" {
		cfg.NPM = "npm"
	}
	npmExecutable, err := exec.LookPath(cfg.NPM)
	if err != nil {
		return Evidence{}, fmt.Errorf("locate npm: %w", err)
	}
	packy, err := filepath.Abs(cfg.Packy)
	if err != nil {
		return Evidence{}, err
	}
	repo, err := filepath.Abs(cfg.SourceRepo)
	if err != nil {
		return Evidence{}, err
	}
	for _, p := range []string{packy, repo} {
		if _, err := os.Stat(p); err != nil {
			return Evidence{}, err
		}
	}
	head, err := hostOutput(ctx, repo, "git", "rev-parse", "HEAD")
	if err != nil {
		return Evidence{}, err
	}
	status, err := hostOutput(ctx, repo, "git", "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return Evidence{}, err
	}
	sandbox, err := os.MkdirTemp("", "packy-claude-smoke-")
	if err != nil {
		return Evidence{}, err
	}
	defer os.RemoveAll(sandbox)
	layout := newSandboxLayout(sandbox)
	if !layout.valid() {
		return Evidence{}, errors.New("invalid sandbox layout")
	}
	for _, root := range layout.writableDirectories() {
		if err := os.MkdirAll(root, 0700); err != nil {
			return Evidence{}, err
		}
	}
	userConfig := filepath.Join(sandbox, "acquisition", "npmrc")
	if err := os.WriteFile(userConfig, nil, 0600); err != nil {
		return Evidence{}, err
	}
	acquireEnv := acquisitionEnv(sandbox, npmExecutable)
	meta, err := sandboxOutput(ctx, sandbox, filepath.Join(sandbox, "acquisition", "home"), acquireEnv, npmExecutable, "view", "@anthropic-ai/claude-code@"+cfg.ClaudeSelector, "version", "dist.integrity", "--json")
	if err != nil {
		return Evidence{}, err
	}
	resolved, integrity, err := ResolveSelector(cfg.ClaudeSelector, meta)
	if err != nil {
		return Evidence{}, err
	}
	_, _, sourceSHA, err := prepareInstallableSource(ctx, sandbox, acquireEnv, repo, cfg.SourceRef, layout.SourceRepository, layout.InstalledSource)
	if err != nil {
		return Evidence{}, err
	}
	if err := selectCatalogSnapshotFixture(ctx, layout, acquireEnv, sourceSHA); err != nil {
		return Evidence{}, err
	}
	install, err := sandboxCommand(ctx, sandbox, npmExecutable, "install", "--prefix", filepath.Join(sandbox, "npm"), "--no-audit", "--no-fund", "@anthropic-ai/claude-code@"+resolved)
	if err != nil {
		return Evidence{}, err
	}
	install.Dir = filepath.Join(sandbox, "acquisition", "home")
	install.Env = acquireEnv
	var installOut bytes.Buffer
	install.Stdout = &installOut
	install.Stderr = &installOut
	if err := install.Run(); err != nil {
		return Evidence{}, fmt.Errorf("install Claude: %w: %s", err, installOut.String())
	}
	claude := filepath.Join(sandbox, "npm", "node_modules", ".bin", "claude")
	digest, err := fileDigest(claude)
	if err != nil {
		return Evidence{}, fmt.Errorf("digest Claude: %w", err)
	}
	externalLog := filepath.Join(sandbox, "external-invocations.log")
	engramStub := `case "${1-}" in
  setup) exit 0 ;;
  mcp)
    [ "${2-}" = "--tools=agent" ] || exit 64
    while IFS= read -r request; do
      case "$request" in
        *'"method":"initialize"'*) printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"protocolVersion":"2024-11-05","capabilities":{"tools":{}},"serverInfo":{"name":"engram-inert","version":"1"}}}' ;;
        *'"method":"tools/list"'*) printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"tools":[]}}' ;;
        *'"method":"tools/call"'*) printf '%s\n' '{"jsonrpc":"2.0","id":1,"result":{"content":[],"isError":false}}' ;;
      esac
    done ;;
  *) exit 64 ;;
esac
`
	if err := writeLoggedStub(filepath.Join(sandbox, "stub-bin", "engram"), externalLog, engramStub); err != nil {
		return Evidence{}, err
	}
	if err := writeLoggedStub(filepath.Join(sandbox, "homebrew", "bin", "engram"), externalLog, engramStub); err != nil {
		return Evidence{}, err
	}
	if err := writeLoggedStub(filepath.Join(sandbox, "stub-bin", "brew"), externalLog, "exit 0\n"); err != nil {
		return Evidence{}, err
	}
	claudeLog := filepath.Join(sandbox, "claude-invocations.log")
	claudeInterposer := filepath.Join(sandbox, "stub-bin", "claude")
	if err := createClaudeInterposer(claudeInterposer, claude, claudeLog); err != nil {
		return Evidence{}, err
	}
	env := restrictedEnv(sandbox, filepath.Dir(claude), filepath.Dir(npmExecutable))
	foreignInstructionPath := filepath.Join(sandbox, "home", ".claude", "CLAUDE.md")
	foreignInstruction := []byte("FOREIGN-BYTE-EXACT-INSTRUCTION\n<!-- operator-owned -->\n")
	foreignMCPPath := filepath.Join(sandbox, "home", ".claude.json")
	foreignMCP := []byte("{\"mcpServers\":{\"foreign\":{\"type\":\"stdio\",\"command\":\"/bin/echo\",\"args\":[\"FOREIGN-BYTE-EXACT-MCP\"],\"env\":{\"SMOKE_SECRET\":\"" + sensitiveFixtureValue + "\"}}}}\n")
	sharedSkillPath := filepath.Join(sandbox, "home", ".agents", "skills", "operator-sentinel", "SKILL.md")
	sharedSkill := []byte("operator-owned shared skill sentinel\n")
	sensitiveFixture := sensitiveFixtureValue
	for path, content := range map[string][]byte{
		foreignInstructionPath: foreignInstruction,
		foreignMCPPath:         foreignMCP,
		sharedSkillPath:        sharedSkill,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			return Evidence{}, err
		}
		if err := os.WriteFile(path, content, 0600); err != nil {
			return Evidence{}, err
		}
	}
	if err := os.WriteFile(filepath.Join(sandbox, "home", "fixture.bin"), []byte(sensitiveFixture), 0600); err != nil {
		return Evidence{}, err
	}
	engramProbe, probeErr := probeEngramStub(ctx, sandbox, filepath.Join(sandbox, "stub-bin", "engram"), env)
	if err := os.WriteFile(externalLog, nil, 0600); err != nil {
		return Evidence{}, err
	}
	before, err := Manifest(sandbox)
	if err != nil {
		return Evidence{}, err
	}
	e := Evidence{SchemaVersion: 4, PackyRef: cfg.SourceRef, PackySHA: sourceSHA, OS: runtime.GOOS, Arch: runtime.GOARCH, RequestedClaudeVersion: cfg.ClaudeSelector, ResolvedClaudeVersion: resolved, ClaudeIntegrity: integrity, ClaudeDigest: digest, Sandbox: sandbox, Before: before}
	e.InstalledSourceSHA = sourceSHA
	e.Assertions.CatalogSnapshotSelected = true
	e.Assertions.EngramStubProtocolVerified = probeErr == nil && engramProbe
	e.Assertions.SensitiveFixtureRedacted = true
	e.Safety = SafetyEvidence{DisposableSandbox: true, AllowlistEnvironment: true, CredentialsScrubbed: true, CommandAllowlist: true, NoInteractiveClaude: true, WriteBoundaryEnforced: probeErr == nil}
	e, err = executeSmoke(ctx, e, smokeContext{
		EvidencePath: cfg.EvidencePath, Sandbox: sandbox, Env: env, Packy: packy,
		ClaudeInterposer: claudeInterposer, ClaudeLog: claudeLog, ExternalLog: externalLog, SourceCheckout: repo,
		Workstation: workstationFixture{
			InstructionPath: foreignInstructionPath, MCPPath: foreignMCPPath, SharedSkillPath: sharedSkillPath,
			Instruction: foreignInstruction, MCP: foreignMCP,
			SharedSkill: sharedSkill, Sensitive: sensitiveFixture,
		},
	})
	if err != nil {
		return e, err
	}
	afterStatus, err := hostOutput(ctx, repo, "git", "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return e, err
	}
	afterHead, err := hostOutput(ctx, repo, "git", "rev-parse", "HEAD")
	if err != nil {
		return e, err
	}
	e.Safety.CheckoutUnchanged = status == afterStatus && strings.TrimSpace(head) == strings.TrimSpace(afterHead)
	e.Safety.ConfiguredWritableRootsConfined = layout.valid()
	e.Safety.EvidencePathOutsideSandbox = e.Safety.ConfiguredWritableRootsConfined && e.Safety.CheckoutUnchanged && !pathWithin(sandbox, cfg.EvidencePath)
	e.Qualification, err = observeAddyQualification(ctx, sandbox, repo, packy, status, env, layout, e)
	if err != nil {
		return e, err
	}
	e.After, err = Manifest(sandbox)
	if err != nil {
		return e, err
	}
	if err := validateAndWriteEvidence(cfg.EvidencePath, e); err != nil {
		return e, err
	}
	return e, nil
}

func observeAddyQualification(ctx context.Context, sandbox, repo, packy, checkoutStatus string, env []string, layout sandboxLayout, e Evidence) (AddyQualificationObservation, error) {
	installedStatus, err := sandboxOutput(ctx, sandbox, layout.Work, env, "git", "-C", layout.InstalledSource, "status", "--porcelain=v1", "--untracked-files=all")
	if err != nil {
		return AddyQualificationObservation{}, fmt.Errorf("observe Installed Source cleanliness: %w", err)
	}
	installedHead, err := sandboxOutput(ctx, sandbox, layout.Work, env, "git", "-C", layout.InstalledSource, "rev-parse", "HEAD")
	if err != nil {
		return AddyQualificationObservation{}, fmt.Errorf("observe Installed Source commit: %w", err)
	}
	processJSON, err := json.Marshal(e.Commands)
	if err != nil {
		return AddyQualificationObservation{}, fmt.Errorf("encode process observation: %w", err)
	}
	processDigest := sha256.Sum256(processJSON)
	observedProcessesSafe := true
	for _, command := range e.Commands {
		switch command.Name {
		case "packy":
			// ValidateEvidence owns the exact Packy argv sequence.
		case "claude":
			if len(command.Args) != 1 || (command.Args[0] != "--version" && command.Args[0] != "version") {
				observedProcessesSafe = false
			}
		default:
			observedProcessesSafe = false
		}
	}
	return AddyQualificationObservation{
		InstalledSource: layout.InstalledSource, InstalledSourceCommit: strings.TrimSpace(installedHead),
		InstalledSourceClean: strings.TrimSpace(installedStatus) == "" && strings.TrimSpace(installedHead) == e.InstalledSourceSHA,
		WritableRoots: AddyWritableRoots{
			Home: layout.Home, XDGConfig: layout.Config, ClaudeConfig: layout.Home,
			State: layout.Data, Package: layout.NPM, Repository: layout.SourceRepository, Acquisition: layout.Acquisition,
		},
		ProcessLogDigest: hex.EncodeToString(processDigest[:]),
		CollectedAt:      time.Now().UTC().Format(time.RFC3339Nano),
		Safety: AddyObservedSafety{
			NoGoRun: filepath.IsAbs(packy) && filepath.Base(packy) != "go", NoDevelopmentPath: !pathWithin(repo, packy) && !pathWithin(repo, layout.InstalledSource),
			NoDirectFixture: cleanAbsolute(repo) && !pathWithin(repo, sandbox), NoUntrackedInput: strings.TrimSpace(checkoutStatus) == "",
			NoAuthentication: observedProcessesSafe, NoModelInvocation: observedProcessesSafe, NoPrint: observedProcessesSafe, NoREPL: observedProcessesSafe,
			NoUpstreamExecute: observedProcessesSafe, NoCredentials: e.Safety.CredentialsScrubbed,
			NoOutsideWrite: e.Safety.WriteBoundaryEnforced,
		},
	}, nil
}

func executeSmoke(ctx context.Context, e Evidence, lc smokeContext) (Evidence, error) {
	evidencePath, sandbox, env := lc.EvidencePath, lc.Sandbox, lc.Env
	packy, claudeInterposer, claudeLog := lc.Packy, lc.ClaudeInterposer, lc.ClaudeLog

	phases := []smokePhase{
		{Kind: phaseClaudeVersion, Argv: []string{claudeInterposer, "--version"}},
		{Kind: phasePackyVersion, Argv: []string{packy, "version"}},
		{Kind: phaseDoctor, Argv: []string{packy, "doctor"}},
		{Kind: phasePackList, Argv: []string{packy, "list"}},
		{Kind: phasePackShow, Argv: []string{packy, "show", "addy"}},
		{Kind: phaseActivationPreview, Argv: []string{packy, "activate", "addy", "--surface", "claude", "--dry-run"}},
		{Kind: phaseActivationApply, Argv: []string{packy, "activate", "addy", "--surface", "claude"}, InteractiveInput: "y\n"},
		{Kind: phasePackStatus, Argv: []string{packy, "status", "addy", "--surface", "claude"}},
	}
	for _, phase := range phases {
		var ce CommandEvidence
		if phase.InteractiveInput == "" {
			ce = runRestricted(ctx, sandbox, filepath.Join(sandbox, "work"), lc.SourceCheckout, env, packy, claudeInterposer, phase.Argv)
		} else {
			ce = runInteractiveRestricted(ctx, sandbox, filepath.Join(sandbox, "work"), lc.SourceCheckout, env, packy, claudeInterposer, phase.InteractiveInput, phase.Argv)
		}
		e.Commands = append(e.Commands, ce)
		if ce.ExitCode != 0 {
			e.Commands = append(e.Commands, readClaudeInvocations(claudeLog)...)
			e.After, _ = Manifest(sandbox)
			_ = writeEvidence(evidencePath, e)
			return e, fmt.Errorf("%s exited %d", ce.Name, ce.ExitCode)
		}
		switch phase.Kind {
		case phaseDoctor:
			e.Assertions.DoctorReportedCoreHealthy = strings.Contains(ce.Stdout, "PASS packy-core:") && strings.Contains(ce.Stdout, "SUMMARY status=healthy")
		case phasePackShow:
			e.Assertions.PreActivationInspectionCausedNoSurfaceChange = preActivationInspectionPreserved(lc.Workstation, sandbox, claudeLog, lc.ExternalLog, e.Before)
		case phaseActivationPreview:
			projection := filepath.Join(sandbox, "home", ".claude", "skills", "api-and-interface-design")
			_, projectionErr := os.Lstat(projection)
			e.Assertions.ActivationPreviewCausedNoChange = strings.Contains(ce.Stdout, "Activation dry-run plan") &&
				strings.Contains(ce.Stdout, "Surface: claude") && os.IsNotExist(projectionErr) &&
				surfacesPreservedWithoutActivation(lc.Workstation, sandbox, e.Before) && claudeVersionOnly(claudeLog) &&
				externalLogEmpty(lc.ExternalLog)
		case phaseActivationApply:
			e.Assertions.RepresentativePackActivated = addyProjectionMatchesInstalledSource(sandbox) &&
				activationResultLine.MatchString(ce.Stdout)
		case phasePackStatus:
			e.Assertions.ReadinessInspectedSeparately = strings.Contains(ce.Stdout, "Readiness: configured=yes, authorized=unknown, usable=unknown")
		}
	}

	fixture := lc.Workstation
	var err error
	e.Assertions.ClaudeInstructionPreserved, err = fileBytesEqual(fixture.InstructionPath, fixture.Instruction)
	if err != nil {
		return e, err
	}
	e.Assertions.ClaudeMCPPreserved, err = fileBytesEqual(fixture.MCPPath, fixture.MCP)
	if err != nil {
		return e, err
	}
	e.Assertions.SharedSkillSentinelPreserved, err = fileBytesEqual(fixture.SharedSkillPath, fixture.SharedSkill)
	if err != nil {
		return e, err
	}
	e.Assertions.NoActivationStateBeforeExplicitActivation = e.Assertions.PreActivationInspectionCausedNoSurfaceChange
	claudeInvocations := readClaudeInvocations(claudeLog)
	e.Commands = append(e.Commands, claudeInvocations...)
	e.Assertions.NoClaudeMutationOperations = onlyClaudeVersionInvocations(claudeInvocations)
	redacted := true
	for _, command := range e.Commands {
		redacted = redacted && !strings.Contains(command.Stdout, fixture.Sensitive) && !strings.Contains(command.Stderr, fixture.Sensitive)
	}
	e.Assertions.SensitiveFixtureRedacted = e.Assertions.SensitiveFixtureRedacted && redacted
	for _, command := range e.Commands {
		if len(command.Args) == 1 && command.Args[0] == "version" && command.Name != "claude" {
			e.PackyVersion = parsePackyVersion(command.Stdout)
			break
		}
	}
	return e, nil
}

func preActivationInspectionPreserved(fixture workstationFixture, sandbox, claudeLog, externalLog string, before []FileEvidence) bool {
	return surfacesPreservedWithoutActivation(fixture, sandbox, before) &&
		reflect.DeepEqual(readClaudeInvocations(claudeLog), []CommandEvidence{{Name: "claude", Args: []string{"version"}, ExitCode: 0}}) &&
		externalLogEmpty(externalLog)
}

func externalLogEmpty(path string) bool {
	data, err := os.ReadFile(path)
	return err == nil && len(data) == 0
}

func surfacesPreservedWithoutActivation(fixture workstationFixture, sandbox string, before []FileEvidence) bool {
	for path, want := range map[string][]byte{
		fixture.InstructionPath: fixture.Instruction,
		fixture.MCPPath:         fixture.MCP,
		fixture.SharedSkillPath: fixture.SharedSkill,
	} {
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, want) {
			return false
		}
	}
	if _, err := os.Stat(filepath.Join(sandbox, "home", ".packy", "packs.json")); !os.IsNotExist(err) {
		return false
	}
	after, err := Manifest(sandbox)
	return err == nil && reflect.DeepEqual(surfaceManifest(before), surfaceManifest(after))
}

func surfaceManifest(items []FileEvidence) []FileEvidence {
	prefixes := []string{"home/.agents", "home/.claude", "home/.claude.json", "home/.codex"}
	result := make([]FileEvidence, 0, len(items))
	for _, item := range items {
		for _, prefix := range prefixes {
			if item.Path == prefix || strings.HasPrefix(item.Path, prefix+"/") {
				result = append(result, item)
				break
			}
		}
	}
	return result
}

func addyProjectionMatchesInstalledSource(sandbox string) bool {
	projection, err := os.ReadFile(filepath.Join(sandbox, "home", ".claude", "skills", "api-and-interface-design", "SKILL.md"))
	if err != nil {
		return false
	}
	source, err := os.ReadFile(filepath.Join(sandbox, "installed-source", "packs", "addy", "skills", "api-and-interface-design", "SKILL.md"))
	return err == nil && bytes.Equal(projection, source)
}

func claudeVersionOnly(claudeLog string) bool {
	return onlyClaudeVersionInvocations(readClaudeInvocations(claudeLog))
}

func onlyClaudeVersionInvocations(invocations []CommandEvidence) bool {
	if len(invocations) == 0 {
		return false
	}
	for _, invocation := range invocations {
		if !reflect.DeepEqual(invocation, CommandEvidence{Name: "claude", Args: []string{"version"}, ExitCode: 0}) {
			return false
		}
	}
	return true
}

func fileBytesEqual(path string, want []byte) (bool, error) {
	got, err := os.ReadFile(path)
	if err != nil {
		return false, err
	}
	return bytes.Equal(got, want), nil
}

func runAllowed(ctx context.Context, sandbox, dir string, env []string, packy, claude string, argv []string) CommandEvidence {
	return runWithReadBoundary(ctx, sandbox, dir, "", env, packy, claude, argv)
}

func runRestricted(ctx context.Context, sandbox, dir, deniedReadRoot string, env []string, packy, claude string, argv []string) CommandEvidence {
	return runWithReadBoundary(ctx, sandbox, dir, deniedReadRoot, env, packy, claude, argv)
}

func runInteractiveRestricted(ctx context.Context, sandbox, dir, deniedReadRoot string, env []string, packy, claude, input string, argv []string) CommandEvidence {
	ce := CommandEvidence{Name: filepath.Base(argv[0]), Args: append([]string(nil), argv[1:]...), ExitCode: -1}
	if !AllowedCommand(packy, claude, argv) {
		ce.Stderr = "forbidden command"
		return ce
	}
	if argv[0] == packy {
		ce.Name = "packy"
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	sandboxed, err := sandboxCommandDenyReads(cctx, sandbox, deniedReadRoot, argv[0], argv[1:]...)
	if err != nil {
		ce.Stderr = err.Error()
		return ce
	}
	scriptArgs := append([]string{"-q", "/dev/null"}, sandboxed.Args...)
	cmd := exec.CommandContext(cctx, "/usr/bin/script", scriptArgs...)
	cmd.Dir = dir
	cmd.Env = env
	stdinRead, stdinWrite, err := os.Pipe()
	if err != nil {
		ce.Stderr = err.Error()
		return ce
	}
	cmd.Stdin = stdinRead
	go func() {
		_, _ = stdinWrite.WriteString(input)
	}()
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err = cmd.Run()
	_ = stdinWrite.Close()
	_ = stdinRead.Close()
	ce.Stdout = out.String()
	ce.Stderr = stderr.String()
	if err == nil {
		ce.ExitCode = 0
	} else if exit, ok := err.(*exec.ExitError); ok {
		ce.ExitCode = exit.ExitCode()
	}
	return ce
}

func runWithReadBoundary(ctx context.Context, sandbox, dir, deniedReadRoot string, env []string, packy, claude string, argv []string) CommandEvidence {
	ce := CommandEvidence{Name: filepath.Base(argv[0]), Args: append([]string(nil), argv[1:]...), ExitCode: -1}
	if !AllowedCommand(packy, claude, argv) {
		ce.Stderr = "forbidden command"
		return ce
	}
	if argv[0] == packy {
		ce.Name = "packy"
	}
	cctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	var cmd *exec.Cmd
	var boundaryErr error
	if deniedReadRoot == "" {
		cmd, boundaryErr = sandboxCommand(cctx, sandbox, argv[0], argv[1:]...)
	} else {
		cmd, boundaryErr = sandboxCommandDenyReads(cctx, sandbox, deniedReadRoot, argv[0], argv[1:]...)
	}
	if boundaryErr != nil {
		ce.Stderr = boundaryErr.Error()
		return ce
	}
	cmd.Dir = dir
	cmd.Env = env
	var out, stderr bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	ce.Stdout = out.String()
	ce.Stderr = stderr.String()
	if err == nil {
		ce.ExitCode = 0
	} else if x, ok := err.(*exec.ExitError); ok {
		ce.ExitCode = x.ExitCode()
	}
	return ce
}

func AllowedCommand(packy, claude string, argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	if argv[0] == claude {
		return len(argv) == 2 && argv[1] == "--version"
	}
	if argv[0] != packy {
		return false
	}
	switch argv[1] {
	case "version", "doctor":
		return len(argv) == 2
	case "list":
		return len(argv) == 2
	case "show":
		return reflect.DeepEqual(argv[1:], []string{"show", "addy"})
	case "activate":
		return reflect.DeepEqual(argv[1:], []string{"activate", "addy", "--surface", "claude", "--dry-run"}) ||
			reflect.DeepEqual(argv[1:], []string{"activate", "addy", "--surface", "claude"})
	case "status":
		return reflect.DeepEqual(argv[1:], []string{"status", "addy", "--surface", "claude"})
	}
	return false
}

func restrictedEnv(root, claudeBin string, runtimeBin ...string) []string {
	pathEntries := []string{filepath.Join(root, "stub-bin"), claudeBin}
	pathEntries = append(pathEntries, runtimeBin...)
	pathEntries = append(pathEntries, "/usr/bin", "/bin")
	return []string{
		"HOME=" + filepath.Join(root, "home"), "XDG_CONFIG_HOME=" + filepath.Join(root, "config"), "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "home"),
		"XDG_CACHE_HOME=" + filepath.Join(root, "cache"), "XDG_DATA_HOME=" + filepath.Join(root, "data"), "TMPDIR=" + filepath.Join(root, "tmp"),
		"PATH=" + strings.Join(pathEntries, string(os.PathListSeparator)), "LANG=C", "LC_ALL=C", "NO_COLOR=1",
		"HOMEBREW_PREFIX=" + filepath.Join(root, "homebrew"),
		"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_AUTOUPDATER=1",
	}
}
func RestrictedEnv(root, claudeBin string) []string { return restrictedEnv(root, claudeBin) }
func acquisitionEnv(root, npmExecutable string) []string {
	out := []string{
		"HOME=" + filepath.Join(root, "acquisition", "home"),
		"XDG_CONFIG_HOME=" + filepath.Join(root, "acquisition", "config"),
		"TMPDIR=" + filepath.Join(root, "acquisition", "tmp"),
		"NPM_CONFIG_CACHE=" + filepath.Join(root, "acquisition", "cache"),
		"NPM_CONFIG_USERCONFIG=" + filepath.Join(root, "acquisition", "npmrc"),
		"PATH=" + filepath.Dir(npmExecutable) + string(os.PathListSeparator) + "/usr/bin:/bin",
	}
	for _, k := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if v, ok := os.LookupEnv(k); ok {
			out = append(out, k+"="+v)
		}
	}
	return out
}

func Manifest(root string) ([]FileEvidence, error) {
	var out []FileEvidence
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == root {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		item := FileEvidence{Path: filepath.ToSlash(rel), Mode: uint32(info.Mode()), Size: info.Size()}
		if info.Mode().IsRegular() {
			item.SHA256, err = fileDigest(path)
			if err != nil {
				return err
			}
		}
		out = append(out, item)
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Path < out[j].Path })
	return out, err
}

func pathWithin(root, path string) bool {
	abs, err := filepath.Abs(path)
	if err != nil {
		return false
	}
	rel, err := filepath.Rel(root, abs)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func ValidateEvidence(e Evidence) error {
	if e.SchemaVersion != 4 || e.PackyVersion == "" || e.PackyRef == "" || len(e.PackySHA) != 40 || e.InstalledSourceSHA != e.PackySHA || e.ResolvedClaudeVersion == "" || e.ClaudeIntegrity == "" || len(e.ClaudeDigest) != 64 {
		return errors.New("missing or malformed canonical evidence")
	}
	packySHA, shaErr := hex.DecodeString(e.PackySHA)
	if shaErr != nil || len(packySHA) != sha1.Size {
		return errors.New("missing or malformed canonical evidence")
	}
	if !validManifestEvidence(e.Before) || !validManifestEvidence(e.After) {
		return errors.New("missing or malformed sandbox manifests")
	}
	s := e.Safety
	if !s.DisposableSandbox || !s.AllowlistEnvironment || !s.CredentialsScrubbed || !s.CommandAllowlist || !s.CheckoutUnchanged || !s.ConfiguredWritableRootsConfined || !s.EvidencePathOutsideSandbox || !s.NoInteractiveClaude || !s.WriteBoundaryEnforced {
		return errors.New("unsafe evidence")
	}
	if len(e.Commands) == 0 {
		return errors.New("evidence has no commands")
	}
	want := []CommandEvidence{
		{Name: "claude", Args: []string{"--version"}},
		{Name: "packy", Args: []string{"version"}},
		{Name: "packy", Args: []string{"doctor"}},
		{Name: "packy", Args: []string{"list"}},
		{Name: "packy", Args: []string{"show", "addy"}},
		{Name: "packy", Args: []string{"activate", "addy", "--surface", "claude", "--dry-run"}},
		{Name: "packy", Args: []string{"activate", "addy", "--surface", "claude"}},
		{Name: "packy", Args: []string{"status", "addy", "--surface", "claude"}},
	}
	if len(e.Commands) <= len(want) {
		return errors.New("evidence command sequence is incomplete")
	}
	for i, command := range want {
		got := e.Commands[i]
		if got.Name != command.Name {
			return errors.New("evidence command sequence is malformed")
		}
		if !reflect.DeepEqual(got.Args, command.Args) {
			return errors.New("evidence command sequence is malformed")
		}
	}
	for i := range want {
		if e.Commands[i].ExitCode != 0 {
			return errors.New("release smoke command failed")
		}
	}
	if !onlyClaudeVersionInvocations(e.Commands[len(want):]) {
		return errors.New("unsafe normalized Claude operation")
	}
	if e.RequestedClaudeVersion != ExactFloor && e.RequestedClaudeVersion != "stable" {
		return errors.New("unsafe Claude selector evidence")
	}
	if e.RequestedClaudeVersion == ExactFloor && e.ResolvedClaudeVersion != ExactFloor {
		return errors.New("exact Claude selector mismatch")
	}
	_, digestErr := hex.DecodeString(e.ClaudeDigest)
	if !strings.HasPrefix(e.ClaudeIntegrity, "sha") || digestErr != nil {
		return errors.New("malformed Claude acquisition evidence")
	}
	a := e.Assertions
	if !a.CatalogSnapshotSelected || !a.DoctorReportedCoreHealthy || !a.ClaudeInstructionPreserved || !a.ClaudeMCPPreserved || !a.SharedSkillSentinelPreserved || !a.PreActivationInspectionCausedNoSurfaceChange || !a.ActivationPreviewCausedNoChange || !a.RepresentativePackActivated || !a.ReadinessInspectedSeparately || !a.NoActivationStateBeforeExplicitActivation || !a.NoClaudeMutationOperations || !a.EngramStubProtocolVerified || !a.SensitiveFixtureRedacted {
		return errors.New("explicit activation assertions are incomplete")
	}
	raw, _ := json.Marshal(e)
	for _, needle := range []string{"ANTHROPIC_API_KEY", "AWS_SECRET_ACCESS_KEY", "OPENAI_API_KEY", sensitiveFixtureValue} {
		if strings.Contains(string(raw), needle) {
			return errors.New("evidence contains credential material")
		}
	}
	return nil
}

func validManifestEvidence(items []FileEvidence) bool {
	if len(items) == 0 {
		return false
	}
	previous := ""
	for _, item := range items {
		if item.Path == "" || filepath.IsAbs(item.Path) || filepath.Clean(item.Path) != item.Path || item.Path == "." || item.Path == ".." || strings.HasPrefix(item.Path, ".."+string(filepath.Separator)) || item.Path <= previous {
			return false
		}
		mode := os.FileMode(item.Mode)
		if item.Size < 0 || mode&^(os.ModePerm|os.ModeDir|os.ModeSymlink) != 0 || (mode.Type() != 0 && mode.Type() != os.ModeDir && mode.Type() != os.ModeSymlink) {
			return false
		}
		if mode.IsRegular() && item.SHA256 == "" {
			return false
		}
		if !mode.IsRegular() && item.SHA256 != "" {
			return false
		}
		if item.SHA256 != "" {
			decoded, err := hex.DecodeString(item.SHA256)
			if err != nil || len(decoded) != sha256.Size {
				return false
			}
		}
		previous = item.Path
	}
	return true
}
func validateAndWriteEvidence(path string, evidence Evidence) error {
	validationErr := ValidateEvidence(evidence)
	writeErr := writeEvidence(path, evidence)
	if validationErr != nil {
		if writeErr != nil {
			return fmt.Errorf("%w; write failed evidence: %v", validationErr, writeErr)
		}
		return validationErr
	}
	return writeErr
}
func probeEngramStub(ctx context.Context, sandbox, executable string, env []string) (bool, error) {
	cmd, err := sandboxCommand(ctx, sandbox, executable, "mcp", "--tools=agent")
	if err != nil {
		return false, err
	}
	cmd.Env = env
	cmd.Stdin = strings.NewReader("{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"initialize\"}\n{\"jsonrpc\":\"2.0\",\"id\":1,\"method\":\"tools/list\"}\n")
	out, err := cmd.Output()
	if err != nil {
		return false, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	return len(lines) == 2 && strings.Contains(lines[0], `"name":"engram-inert"`) && strings.Contains(lines[1], `"tools":[]`), nil
}
func writeEvidence(path string, e Evidence) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(e, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	return os.WriteFile(path, b, 0600)
}
func fileDigest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:]), nil
}
func writeStub(path, body string) error { return os.WriteFile(path, []byte(body), 0700) }

func writeLoggedStub(path, logPath, body string) error {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	script := "#!/bin/sh\nprintf '%s\\n' invoked >> " + quote(logPath) + "\n" + body
	return writeStub(path, script)
}

// createClaudeInterposer makes the command policy independently enforceable for
// Claude calls made inside Packy. The log contains only operation names and exit
// codes, never MCP definitions, command arguments, or environment values.
func createClaudeInterposer(path, realClaude, logPath string) error {
	quote := func(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }
	body := `#!/bin/sh
set -u
real=` + quote(realClaude) + `
log=` + quote(logPath) + `
op=
case "$#:$1" in
  1:--version) op=version ;;
  *)
    if [ "$1" != mcp ] || [ "$#" -lt 2 ]; then exit 126; fi
    case "$2" in
      list) [ "$#" -eq 2 ] || exit 126; op=mcp-list ;;
      get) [ "$#" -eq 3 ] && [ -n "$3" ] || exit 126; op=mcp-get ;;
      remove) [ "$#" -eq 5 ] && [ -n "$3" ] && [ "$4" = --scope ] && [ "$5" = user ] || exit 126; op=mcp-remove ;;
      add)
        [ "$#" -ge 8 ] && [ -n "$3" ] && [ "$4" = --scope ] && [ "$5" = user ] && [ "$6" = -- ] && [ -n "$7" ] || exit 126
        op=mcp-add ;;
      *) exit 126 ;;
    esac ;;
esac
"$real" "$@"
code=$?
printf '%s|%s\n' "$op" "$code" >> "$log"
exit "$code"
`
	return writeStub(path, body)
}

func readClaudeInvocations(path string) []CommandEvidence {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []CommandEvidence
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		parts := strings.Split(line, "|")
		if len(parts) != 2 {
			continue
		}
		code, err := strconv.Atoi(parts[1])
		if err != nil {
			continue
		}
		out = append(out, CommandEvidence{Name: "claude", Args: []string{parts[0]}, ExitCode: code})
	}
	return out
}
func hostOutput(ctx context.Context, dir, name string, args ...string) (string, error) {
	return hostOutputEnv(ctx, dir, nil, name, args...)
}
func hostOutputEnv(ctx context.Context, dir string, env []string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s", name, err, out.String())
	}
	return out.String(), nil
}
func sandboxCommand(ctx context.Context, writableRoot, name string, args ...string) (*exec.Cmd, error) {
	return sandboxCommandDenyReads(ctx, writableRoot, "", name, args...)
}

func sandboxCommandDenyReads(ctx context.Context, writableRoot, deniedReadRoot, name string, args ...string) (*exec.Cmd, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New("enforceable smoke write boundary requires macOS sandbox-exec")
	}
	if !filepath.IsAbs(writableRoot) {
		return nil, errors.New("sandbox writable root must be absolute")
	}
	if resolved, err := filepath.EvalSymlinks(writableRoot); err == nil {
		writableRoot = resolved
	}
	escaped := strings.ReplaceAll(writableRoot, "\"", "\\\"")
	profile := `(version 1)(allow default)(deny file-write*)(allow file-write* (literal "/dev/null") (subpath "` + escaped + `"))`
	if deniedReadRoot != "" {
		if !filepath.IsAbs(deniedReadRoot) {
			return nil, errors.New("sandbox denied read root must be absolute")
		}
		if resolved, err := filepath.EvalSymlinks(deniedReadRoot); err == nil {
			deniedReadRoot = resolved
		}
		denied := strings.ReplaceAll(deniedReadRoot, "\"", "\\\"")
		profile += `(deny file-read* (subpath "` + denied + `"))`
	}
	argv := append([]string{"-p", profile, name}, args...)
	return exec.CommandContext(ctx, "/usr/bin/sandbox-exec", argv...), nil
}
func sandboxOutput(ctx context.Context, writableRoot, dir string, env []string, name string, args ...string) (string, error) {
	cmd, err := sandboxCommand(ctx, writableRoot, name, args...)
	if err != nil {
		return "", err
	}
	cmd.Dir = dir
	cmd.Env = env
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("%s: %w: %s%s", name, err, stdout.String(), stderr.String())
	}
	return stdout.String(), nil
}

// prepareInstallableSource leaves the proved checkout untouched while creating
// a clean, exact candidate checkout used to build the disposable snapshot.
func prepareInstallableSource(ctx context.Context, sandbox string, env []string, sourceRepo, requestedRef, destination, installedDestination string) (repository, ref, sha string, err error) {
	resolved, err := hostOutput(ctx, sourceRepo, "git", "rev-parse", "--verify", "--end-of-options", requestedRef+"^{commit}")
	if err != nil {
		return "", "", "", fmt.Errorf("resolve requested source ref %q: %w", requestedRef, err)
	}
	resolved = strings.TrimSpace(resolved)
	if len(resolved) != 40 {
		return "", "", "", fmt.Errorf("requested source ref resolved to malformed SHA %q", resolved)
	}
	if _, err := sandboxOutput(ctx, sandbox, filepath.Join(sandbox, "work"), env, "git", "clone", "--no-checkout", "--no-hardlinks", sourceRepo, destination); err != nil {
		return "", "", "", fmt.Errorf("create disposable source repository: %w", err)
	}
	if _, err := sandboxOutput(ctx, sandbox, destination, env, "git", "branch", "--force", syntheticSourceRef, resolved); err != nil {
		return "", "", "", fmt.Errorf("create installable source ref: %w", err)
	}
	if _, err := sandboxOutput(ctx, sandbox, filepath.Join(sandbox, "work"), env, "git", "clone", "--branch", syntheticSourceRef, "--single-branch", "--no-hardlinks", destination, installedDestination); err != nil {
		return "", "", "", fmt.Errorf("create installed source fixture: %w", err)
	}
	return destination, syntheticSourceRef, resolved, nil
}

type catalogSnapshotFixtureSource struct {
	release catalogstore.Release
}

func (s catalogSnapshotFixtureSource) Release(context.Context, catalogstore.Registration, string) (catalogstore.Release, error) {
	return s.release, nil
}

type smokeCatalogOriginResolver struct {
	sandbox  string
	work     string
	env      []string
	root     string
	resolved map[string]string
}

func (r *smokeCatalogOriginResolver) Resolve(ctx context.Context, origin cataloglayout.Origin) (string, error) {
	key := origin.Repository + "\x00" + origin.Commit
	if resolved := r.resolved[key]; resolved != "" {
		return resolved, nil
	}
	sum := sha256.Sum256([]byte(key))
	target := filepath.Join(r.root, hex.EncodeToString(sum[:]))
	if _, err := sandboxOutput(ctx, r.sandbox, r.work, r.env, "git", "clone", "--no-checkout", "https://github.com/"+origin.Repository+".git", target); err != nil {
		return "", fmt.Errorf("clone public origin %s: %w", origin.Repository, err)
	}
	if _, err := sandboxOutput(ctx, r.sandbox, target, r.env, "git", "checkout", "--detach", origin.Commit); err != nil {
		return "", fmt.Errorf("checkout public origin %s@%s: %w", origin.Repository, origin.Commit, err)
	}
	r.resolved[key] = target
	return target, nil
}

func selectCatalogSnapshotFixture(ctx context.Context, layout sandboxLayout, env []string, commit string) error {
	originRoot := filepath.Join(layout.Acquisition, "catalog-origins")
	if err := os.MkdirAll(originRoot, 0o700); err != nil {
		return err
	}
	resolver := &smokeCatalogOriginResolver{
		sandbox: layout.Root, work: layout.Work, env: env, root: originRoot, resolved: map[string]string{},
	}
	validation, err := cataloglayout.ValidateCatalogProject(ctx, layout.InstalledSource, "", resolver)
	if err != nil {
		return fmt.Errorf("validate disposable Catalog Snapshot fixture: %w", err)
	}
	result, err := cataloglayout.BuildCatalogSnapshot(ctx, layout.InstalledSource, validation, cataloglayout.CatalogSnapshotSource{
		Repository: "yersonargotev/packy-catalog",
		Commit:     commit,
		Builder:    "yersonargotev/packy@" + commit,
	}, filepath.Join(layout.Acquisition, "catalog-snapshot"))
	if err != nil {
		return fmt.Errorf("build disposable Catalog Snapshot fixture: %w", err)
	}
	archive, err := os.ReadFile(result.ArchivePath)
	if err != nil {
		return err
	}
	checksum, err := os.ReadFile(result.ChecksumPath)
	if err != nil {
		return err
	}
	digest := func(data []byte) string {
		sum := sha256.Sum256(data)
		return hex.EncodeToString(sum[:])
	}
	release := catalogstore.Release{
		Repository:          "yersonargotev/packy-catalog",
		Tag:                 "catalog-" + commit,
		Commit:              commit,
		Publisher:           "github-actions[bot]",
		Published:           true,
		Immutable:           true,
		AttestationVerified: true,
		Assets: []catalogstore.Asset{
			{Name: "catalog-snapshot.tar.gz", SHA256: digest(archive), Data: archive},
			{Name: "SHA256SUMS", SHA256: digest(checksum), Data: checksum},
		},
	}
	if _, err := catalogstore.New(catalogstore.DefaultDataRoot(layout.Home), catalogSnapshotFixtureSource{release: release}).AcquireLatest(ctx, catalogstore.Official().Repository); err != nil {
		return fmt.Errorf("select disposable Catalog Snapshot fixture: %w", err)
	}
	return nil
}

func parsePackyVersion(s string) string {
	f := strings.Fields(s)
	if len(f) >= 3 && f[0] == "packy" && f[1] == "version" {
		return f[2]
	}
	return ""
}
