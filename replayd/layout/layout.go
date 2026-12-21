// Package layout owns the names and permissions of the files that a replay writes.
package layout

// LinesFile holds one JSON line per replayed height.
const LinesFile = "lines.jsonl"

// MessageIndexFile maps message type URLs to heights.
const MessageIndexFile = "msgindex.json"

// DivergenceDir holds one directory per divergent height.
const DivergenceDir = "divergence"

// ReportFile is the report inside a divergence directory.
const ReportFile = "report.json"

// ReferenceSide and CandidateSide name the two apps in file names and in the divergence report.
const (
	ReferenceSide = "reference"
	CandidateSide = "candidate"
)

// DirPerm and FilePerm are the permissions of the directories and files that a replay creates.
const (
	DirPerm  = 0o755
	FilePerm = 0o644
)

// ChangesetFile is the name of a side's changeset inside a divergence directory.
func ChangesetFile(side string) string { return side + "_changeset.jsonl" }

// FinalizeFile is the name of a side's FinalizeBlock response inside a divergence directory.
func FinalizeFile(side string) string { return side + "_finalize.json" }
