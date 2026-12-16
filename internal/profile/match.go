package profile

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/crmne/hyprmoncfg/internal/hypr"
	"github.com/crmne/hyprmoncfg/internal/scaling"
)

type MatchResult struct {
	Score                   int
	ConnectedEnabledOutputs int

	// Score breakdown, so callers can explain the number they show.
	// Every field counts outputs, not points.
	EnabledMatched    int // profile outputs enabled here and currently connected
	DisabledMatched   int // profile outputs kept off here and currently connected
	MissingOutputs    int // profile outputs enabled here but not connected
	MissingOffOutputs int // profile outputs kept off here and not connected either
	UnknownOutputs    int // connected outputs this profile says nothing about
	// ModelMatched counts saved displays this profile places on a connected
	// unit of the same make and model but a different serial, because no
	// saved profile knows that unit exactly. See modelMatches.
	ModelMatched int
	// With the lid closed and an external connected, built-in panels are
	// counted apart: the closed-lid policy turns them off either way, so a
	// profile that already keeps them off describes the setup better.
	LidClosedKeptOff int // built-in panels kept off here, lid closed
	LidClosedOn      int // built-in panels this profile turns on, lid closed
}

// ExactDisplayMatch reports whether the profile describes the complete set of
// displays connected right now. A connected display may deliberately be kept
// off; that is still an exact setup match as long as the profile knows about
// it. Layout, mode, and workspace differences are intentionally irrelevant.
// A display matched only by model is a different unit, so it is not exact.
func (r MatchResult) ExactDisplayMatch() bool {
	return r.ConnectedEnabledOutputs > 0 &&
		r.ModelMatched == 0 &&
		r.MissingOutputs == 0 &&
		r.MissingOffOutputs == 0 &&
		r.UnknownOutputs == 0
}

type MatchReasonKind string

const (
	MatchReasonConnected           MatchReasonKind = "connected"
	MatchReasonConnectedKeptOff    MatchReasonKind = "connected_kept_off"
	MatchReasonNotConnected        MatchReasonKind = "not_connected"
	MatchReasonNotConnectedKeptOff MatchReasonKind = "not_connected_kept_off"
	MatchReasonConnectedUnknown    MatchReasonKind = "connected_unknown"
	MatchReasonConnectedSameModel  MatchReasonKind = "connected_same_model"
	MatchReasonLidClosedKeptOff    MatchReasonKind = "lid_closed_kept_off"
	MatchReasonLidClosedOn         MatchReasonKind = "lid_closed_on"
)

type MatchReason struct {
	Kind   MatchReasonKind `json:"kind"`
	Count  int             `json:"count"`
	Points int             `json:"points"`
}

// Score weights, exported so the breakdown can be rendered as arithmetic.
// Every output a profile names but cannot find costs something, so the profile
// that describes exactly the connected displays wins over one that also
// carries rules for displays that are not here.
const (
	ScoreEnabledMatch     = 100
	ScoreDisabledMatch    = 50
	ScoreMissingOutput    = -30
	ScoreMissingOffOutput = -10
	ScoreUnknownOutput    = -20
)

// ExplainMatch exposes the score arithmetic in display-neutral terms so every
// frontend can explain profile matching without copying the scoring rules.
func ExplainMatch(result MatchResult) []MatchReason {
	candidates := []MatchReason{
		{Kind: MatchReasonConnected, Count: result.EnabledMatched, Points: result.EnabledMatched * ScoreEnabledMatch},
		{Kind: MatchReasonConnectedSameModel, Count: result.ModelMatched, Points: result.ModelMatched * ScoreModelMatch},
		{Kind: MatchReasonConnectedKeptOff, Count: result.DisabledMatched, Points: result.DisabledMatched * ScoreDisabledMatch},
		{Kind: MatchReasonNotConnected, Count: result.MissingOutputs, Points: result.MissingOutputs * ScoreMissingOutput},
		{Kind: MatchReasonNotConnectedKeptOff, Count: result.MissingOffOutputs, Points: result.MissingOffOutputs * ScoreMissingOffOutput},
		{Kind: MatchReasonConnectedUnknown, Count: result.UnknownOutputs, Points: result.UnknownOutputs * ScoreUnknownOutput},
		{Kind: MatchReasonLidClosedKeptOff, Count: result.LidClosedKeptOff, Points: result.LidClosedKeptOff * ScoreEnabledMatch},
		{Kind: MatchReasonLidClosedOn, Count: result.LidClosedOn, Points: result.LidClosedOn * ScoreDisabledMatch},
	}
	reasons := make([]MatchReason, 0, len(candidates))
	for _, reason := range candidates {
		if reason.Count > 0 {
			reasons = append(reasons, reason)
		}
	}
	return reasons
}

// MatchOptions carries what matching needs to know beyond the displays.
type MatchOptions struct {
	// LidClosed means a laptop's lid is closed. With an external connected,
	// the closed-lid policy turns built-in panels off whatever the profile
	// says, so a profile saved for that setup should win over one that
	// turns the panel on only to have it turned off again.
	LidClosed bool
	// OrientationQuarters is how far the device's orientation sensor turns
	// panels that rotate automatically. Live state matches a profile when it
	// is that profile turned this far.
	OrientationQuarters int

	// knownHardware holds every display identity the saved profiles name
	// exactly; see WithProfiles. Nil means only the evaluated profile is
	// known, which is what a lone EvaluateMatch can see.
	knownHardware map[string]struct{}
}

func EvaluateMatch(p Profile, monitors []hypr.Monitor) MatchResult {
	return EvaluateMatchWith(p, monitors, MatchOptions{})
}

func EvaluateMatchWith(p Profile, monitors []hypr.Monitor, opts MatchOptions) MatchResult {
	p.Normalize()
	if len(monitors) == 0 || len(p.Outputs) == 0 {
		return MatchResult{}
	}

	connected := make(map[string]int, len(monitors))
	builtIn := make(map[string]bool, len(monitors))
	externalConnected := false
	for _, m := range monitors {
		connected[m.HardwareKey()]++
		if m.IsInternal() {
			builtIn[m.HardwareKey()] = true
		} else if m.Name != "FALLBACK" {
			externalConnected = true
		}
	}
	lidRule := opts.LidClosed && externalConnected

	profileEnabled := make(map[string]int, len(p.Outputs))
	profileKnown := make(map[string]int, len(p.Outputs))
	for _, o := range p.Outputs {
		matchKey := o.MatchIdentity()
		profileKnown[matchKey]++
		if o.Enabled {
			profileEnabled[matchKey]++
		}
	}
	if len(profileEnabled) == 0 {
		return MatchResult{}
	}

	enabledMatch := 0
	disabledMatch := 0
	lidKeptOff := 0
	lidOn := 0
	for key, connectedCount := range connected {
		enabledForKey := min(connectedCount, profileEnabled[key])
		disabledForKey := 0
		if disabledKnown := profileKnown[key] - profileEnabled[key]; disabledKnown > 0 {
			disabledForKey = min(connectedCount-enabledForKey, disabledKnown)
		}
		if lidRule && builtIn[key] {
			lidOn += enabledForKey
			lidKeptOff += disabledForKey
			continue
		}
		enabledMatch += enabledForKey
		disabledMatch += disabledForKey
	}

	missingFromCurrent := 0
	for key, wanted := range profileEnabled {
		missingFromCurrent += max(0, wanted-connected[key])
	}
	missingOffFromCurrent := 0
	for key, known := range profileKnown {
		wantedOff := known - profileEnabled[key]
		if wantedOff <= 0 {
			continue
		}
		// Connected outputs are claimed by the profile's enabled entries
		// first, so only what is left over can cover the disabled ones.
		spare := max(0, connected[key]-min(connected[key], profileEnabled[key]))
		missingOffFromCurrent += max(0, wantedOff-spare)
	}
	unknownCurrent := 0
	for key, connectedCount := range connected {
		unknownCurrent += max(0, connectedCount-profileKnown[key])
	}

	// A saved display matched only by model was counted as missing, and the
	// unit standing in for it as unknown. It is neither.
	modelMatched := len(modelMatches(p, monitors, opts.knownHardware))
	missingFromCurrent -= modelMatched
	unknownCurrent -= modelMatched

	result := MatchResult{
		EnabledMatched:    enabledMatch,
		DisabledMatched:   disabledMatch,
		MissingOutputs:    missingFromCurrent,
		MissingOffOutputs: missingOffFromCurrent,
		UnknownOutputs:    unknownCurrent,
		ModelMatched:      modelMatched,
		LidClosedKeptOff:  lidKeptOff,
		LidClosedOn:       lidOn,
	}
	// A profile that would leave every connected output off is not a
	// candidate at all, so it keeps a zero score and no partial credit.
	if enabledMatch+lidOn+modelMatched == 0 {
		return result
	}

	// High reward for enabled match, moderate reward for disabled match,
	// moderate penalty for mismatch. With the lid closed, a built-in panel
	// kept off counts like a match and one turned on like a kept-off one.
	result.Score = enabledMatch*ScoreEnabledMatch + disabledMatch*ScoreDisabledMatch +
		lidKeptOff*ScoreEnabledMatch + lidOn*ScoreDisabledMatch +
		modelMatched*ScoreModelMatch +
		missingFromCurrent*ScoreMissingOutput + missingOffFromCurrent*ScoreMissingOffOutput +
		unknownCurrent*ScoreUnknownOutput
	result.ConnectedEnabledOutputs = enabledMatch + lidOn + modelMatched
	return result
}

func MatchScore(p Profile, monitors []hypr.Monitor) int {
	return EvaluateMatch(p, monitors).Score
}

func BestMatch(profiles []Profile, monitors []hypr.Monitor) (Profile, int, bool) {
	return BestMatchWith(profiles, monitors, MatchOptions{})
}

func BestMatchWith(profiles []Profile, monitors []hypr.Monitor, opts MatchOptions) (Profile, int, bool) {
	if opts.knownHardware == nil {
		opts = opts.WithProfiles(profiles)
	}
	type candidate struct {
		profile Profile
		score   int
	}
	candidates := make([]candidate, 0, len(profiles))
	for _, p := range profiles {
		score := EvaluateMatchWith(p, monitors, opts).Score
		if score <= 0 {
			continue
		}
		candidates = append(candidates, candidate{profile: p, score: score})
	}
	if len(candidates) == 0 {
		return Profile{}, 0, false
	}
	sort.SliceStable(candidates, func(i, j int) bool {
		if candidates[i].score != candidates[j].score {
			return candidates[i].score > candidates[j].score
		}
		if candidates[i].profile.Priority != candidates[j].profile.Priority {
			return candidates[i].profile.Priority > candidates[j].profile.Priority
		}
		return strings.ToLower(candidates[i].profile.Name) < strings.ToLower(candidates[j].profile.Name)
	})
	return candidates[0].profile, candidates[0].score, true
}

func ExactStateMatch(profiles []Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule) (Profile, bool) {
	index, ok := exactStateMatchIndex(profiles, monitors, rules)
	if !ok {
		return Profile{}, false
	}
	return profiles[index], true
}

// OrientedExactStateMatch finds the saved profile whose layout, turned by
// the device's orientation, is the live state. It returns the upright
// profile.
func OrientedExactStateMatch(profiles []Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule, quarters int) (Profile, bool) {
	index, ok := exactStateMatchIndex(OrientedProfiles(profiles, quarters), monitors, rules)
	if !ok {
		return Profile{}, false
	}
	return profiles[index], true
}

func exactStateMatchIndex(profiles []Profile, monitors []hypr.Monitor, rules []hypr.WorkspaceRule) (int, bool) {
	if len(profiles) == 0 || len(monitors) == 0 {
		return 0, false
	}

	current := FromState("", monitors, rules)
	known := knownHardware(profiles)
	match := 0
	matches := 0
	for index, candidate := range profiles {
		// A profile applied to another unit of the same model is on screen
		// when its layout is, on that unit.
		candidate, _ = bindModelMatches(candidate, monitors, known)
		// An automatically extended layout is a draft, even if its known
		// displays still have exactly their saved settings.
		if !candidate.DisableUnknownOutputs && len(OmittedMonitors(candidate, monitors)) > 0 {
			continue
		}
		if !profilesShareEffectiveState(candidate, current, monitors) {
			continue
		}
		match = index
		matches++
		if matches > 1 {
			return 0, false
		}
	}
	return match, matches == 1
}

func profilesShareEffectiveState(a, b Profile, monitors []hypr.Monitor) bool {
	a = withOmittedMonitorsDisabled(a, monitors)
	b = withOmittedMonitorsDisabled(b, monitors)
	a.Normalize()
	b.Normalize()
	if !outputsShareEffectiveState(a.Outputs, b.Outputs) {
		return false
	}

	aRules := effectiveWorkspaceRules(a, monitors)
	bRules := effectiveWorkspaceRules(b, monitors)
	if len(aRules) != len(bRules) {
		return false
	}
	for idx := range aRules {
		if aRules[idx].Workspace != bRules[idx].Workspace {
			return false
		}
		if !workspaceRuleTargetsEqual(aRules[idx], bRules[idx]) {
			return false
		}
		if aRules[idx].Default != bRules[idx].Default || aRules[idx].Persistent != bRules[idx].Persistent {
			return false
		}
	}
	return true
}

func withOmittedMonitorsDisabled(p Profile, monitors []hypr.Monitor) Profile {
	omitted := OmittedMonitors(p, monitors)
	if len(omitted) == 0 {
		return p
	}

	matchCounts := hypr.MonitorMatchCounts(monitors)
	p.Outputs = append([]OutputConfig(nil), p.Outputs...)
	for _, monitor := range omitted {
		p.Outputs = append(p.Outputs, OutputConfig{
			Key:         hypr.MonitorOutputKey(monitor, matchCounts),
			MatchKey:    monitor.HardwareKey(),
			Name:        monitor.Name,
			Description: monitor.Description,
			Make:        monitor.Make,
			Model:       monitor.Model,
			Serial:      monitor.Serial,
			Enabled:     false,
		})
	}
	return p
}

func outputsShareEffectiveState(a, b []OutputConfig) bool {
	if len(a) != len(b) {
		return false
	}

	byKey := make(map[string]OutputConfig, len(a))
	for _, output := range a {
		byKey[output.Key] = output
	}

	for _, output := range b {
		left, ok := byKey[output.Key]
		if !ok {
			return false
		}
		if !outputConfigsShareEffectiveState(left, output) {
			return false
		}
	}
	return true
}

func outputConfigsShareEffectiveState(a, b OutputConfig) bool {
	if a.Key != b.Key || a.Enabled != b.Enabled {
		return false
	}
	if !a.Enabled {
		return true
	}
	// A mirroring output shows its source's image, and Hyprland places and
	// drives it as it sees fit: the position it reports is not the one we
	// asked for. Only the mirror target is ours to compare, which is how
	// apply verification already treats it.
	if a.MirrorOf != "" || b.MirrorOf != "" {
		return a.MirrorOf == b.MirrorOf
	}

	// Only compare fields that hyprctl accurately reports. Config-only
	// fields (VRR mode, EDID luminance/overrides, SDR EOTF, ICC) are
	// excluded because FromState cannot populate them from live state.
	return a.NormalizedMode() == b.NormalizedMode() &&
		a.X == b.X &&
		a.Y == b.Y &&
		stateScalesEqual(a.Width, a.Height, a.Scale, b.Scale) &&
		a.Transform == b.Transform &&
		effectiveBitdepth(a.Bitdepth) == effectiveBitdepth(b.Bitdepth) &&
		colorPresetsAgree(a.CM, b.CM) &&
		effectiveSDRMultiplier(a.SDRBrightness) == effectiveSDRMultiplier(b.SDRBrightness) &&
		effectiveSDRMultiplier(a.SDRSaturation) == effectiveSDRMultiplier(b.SDRSaturation) &&
		a.SDRMinLuminance == b.SDRMinLuminance &&
		a.SDRMaxLuminance == b.SDRMaxLuminance
}

func effectiveBitdepth(value int) int {
	if value == 0 {
		return 8
	}
	return value
}

func effectiveCM(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" {
		return "srgb"
	}
	return value
}

// Auto resolves to sRGB or wide gamut, not an arbitrary preset. Only the
// requested side is flexible: a live "auto" cannot prove HDR is active.
func colorPresetsAgree(requested, live string) bool {
	requested, live = effectiveCM(requested), effectiveCM(live)
	return requested == live || requested == "auto" && (live == "srgb" || live == "wide")
}

func effectiveSDRMultiplier(value float64) float64 {
	if value == 0 {
		return 1
	}
	return value
}

func MonitorSetHash(monitors []hypr.Monitor) string {
	if len(monitors) == 0 {
		return "none"
	}
	keys := make([]string, 0, len(monitors))
	for _, m := range monitors {
		keys = append(keys, m.HardwareKey())
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func MonitorStateHash(monitors []hypr.Monitor) string {
	if len(monitors) == 0 {
		return "none"
	}

	states := make([]string, 0, len(monitors))
	for _, m := range monitors {
		states = append(states, monitorStateSignature(m))
	}
	sort.Strings(states)
	return strings.Join(states, ",")
}

func monitorStateSignature(m hypr.Monitor) string {
	return fmt.Sprintf(
		"%s|%s|disabled=%t|%dx%d@%.2f|%dx%d|scale=%s|transform=%d|vrr=%d|fmt=%s|cm=%s|sdrbr=%.2f|sdrsat=%.2f|sdrmin=%.3f|sdrmax=%d",
		m.HardwareKey(),
		strings.ToLower(strings.TrimSpace(m.Name)),
		m.Disabled,
		m.Width,
		m.Height,
		m.RefreshRate,
		m.X,
		m.Y,
		strconv.FormatFloat(normalizeStateScale(m.Width, m.Height, m.Scale), 'f', 5, 64),
		m.Transform,
		m.VRR,
		m.CurrentFormat,
		m.ColorManagementPreset,
		m.SDRBrightness,
		m.SDRSaturation,
		m.SDRMinLuminance,
		m.SDRMaxLuminance,
	)
}

func normalizeStateScale(width, height int, scale float64) float64 {
	return scaling.Round(scaling.Default(scale))
}

func stateScalesEqual(width, height int, a, b float64) bool {
	a = normalizeStateScale(width, height, a)
	b = normalizeStateScale(width, height, b)
	return a == b || ScaleMatchesRoundedReadback(width, height, a, b)
}

func ScaleMatchesRoundedReadback(width, height int, savedScale, reportedScale float64) bool {
	savedScale = normalizeStateScale(width, height, savedScale)
	reportedScale = normalizeStateScale(width, height, reportedScale)
	if savedScale == reportedScale {
		return true
	}
	if !scaling.Sharp(width, height, savedScale) || scaling.Sharp(width, height, reportedScale) {
		return false
	}
	return roundScaleForHyprlandReadback(savedScale) == roundScaleForHyprlandReadback(reportedScale)
}

func roundScaleForHyprlandReadback(scale float64) float64 {
	return math.Round(scale*100) / 100
}

// effectiveWorkspaceRules are the rules a profile leaves loaded in Hyprland.
// One whose per-display workspaces Omarchy runs loads none, so the live
// state, which has none either, still matches it exactly.
func effectiveWorkspaceRules(p Profile, monitors []hypr.Monitor) []WorkspaceRule {
	if DelegatesWorkspaces(p) {
		return nil
	}
	return ResolveWorkspaceRules(p, monitors)
}
