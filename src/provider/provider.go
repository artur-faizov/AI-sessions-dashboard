// Package provider defines the contract every dashboard data source implements
// and the payload types they produce. It is a leaf package: provider
// implementations (src/provider/<name>) and the dashboard shell both import it,
// and it imports neither.
package provider

// SegmentProvider is implemented by providers that can tell what a session
// did between its AI calls (tools, subagents, waiting for the human).
type SegmentProvider interface {
	SessionSegments(sid string) ([]Seg, error)
}

// Provider is a data source behind the dashboard API (opencode sqlite DB,
// Claude Code projects dir, ...).
type Provider interface {
	// Name is the unique identifier used by --provider / PROVIDER and as the
	// prefix of the qualified session ids ("<name>:<id>"); it must not contain ":".
	Name() string
	// Available returns nil when the data source is present; the error names the missing path.
	Available() error
	// DataPath is the source root (db file, projects dir) shown in logs and the UI.
	DataPath() string
	// FatalWhenMissing reports whether startup exits when Available fails for a
	// provider named by --provider (false => serve anyway so the user can pick a
	// data path). Without a filter, providers without data are just left out.
	FatalWhenMissing() bool

	// BuildTree is BuildTreeBeats with beats for the last BeatWindowMS.
	BuildTree(nowMS int64) ([]*SessionNode, error)
	// BuildTreeBeats builds the tree; nodes that WantBeats(n, beatsFrom)
	// carry their beats (at least those from beatsFrom on).
	BuildTreeBeats(nowMS, beatsFrom int64) ([]*SessionNode, error)
	SessionCalls(sid string) ([]CallRec, error)
	SessionPrompt(sid string) ([]string, error)
	// CallTrigger returns nil, nil when the message is unknown.
	CallTrigger(mid string) (*TriggerResp, error)

	// PathSwitchable reports whether SetDataPath is supported at runtime.
	PathSwitchable() bool
	// SetDataPath validates path and switches to it; on error the previous path stays active.
	SetDataPath(path string) error
	// Candidates lists autodetected data paths for the picker (nil when not switchable).
	Candidates() []string
}

// DefaultPather is implemented by path-switchable providers that have an
// autodetected data path to go back to (the settings "reset to default").
type DefaultPather interface {
	DefaultPath() string
}

// SettledProvider is implemented by providers that can tell whether a
// recorded call finished for good: its trigger and reply texts will not
// change anymore. The dashboard caches the texts of such a call even when
// it is the session's last; without the interface the last call is re-read
// on every poll, as it may still be running.
type SettledProvider interface {
	CallSettled(c CallRec) bool
}

// ContextProvider is implemented by providers that can tell what the input
// context of an AI call was made of. CallContext returns nil, nil when the
// call is unknown or its composition cannot be told (only a session's first
// call is supported for now).
type ContextProvider interface {
	CallContext(mid string) (*ContextResp, error)
}

// ContextCapturer is implemented by context providers that can capture the
// real prefix of a call: run the tool once in the session's folder against a
// record-only fake API (see src/provider/capture). CaptureContext stores the
// capture and returns the refreshed composition, nil, nil when the call is
// unknown or not one it can capture. It may take up to a minute.
type ContextCapturer interface {
	CaptureContext(mid string) (*ContextResp, error)
}
