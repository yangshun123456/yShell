package backend

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

const (
	// Optional license endpoint (disabled in open-source build)
	LicenseApp      = ""
	LicenseEndpoint = ""
)

var GeneratedCleanupRules = strings.Join([]string{
	"仅在用户明确要求删除时生成删除命令。必须使用用户明确指定的非根目录绝对路径。",
	"禁止先 cd 再用 rm 删除相对路径，禁止 rm -rf ./*、rm -rf * 或类似相对通配符。",
	"清空目录并保留目录本身时，优先使用 find '/明确的绝对目录' -mindepth 1 -maxdepth 1 -exec rm -rf -- {} +，同时覆盖隐藏项。若使用 rm 通配符，每个通配符都必须带上明确的绝对目录前缀。",
	"路径不明确时询问用户。禁止清空根目录或使用变量、当前目录推断删除目标。",
}, " ")

const ExtractionScript = `
import sys, os, pathlib, zipfile, tarfile, tempfile, shutil, stat
src, dest = sys.argv[1:]
def target(root, name):
    parts = pathlib.PurePosixPath(name)
    if parts.is_absolute() or '..' in parts.parts:
        raise ValueError('Unsafe archive path')
    return root.joinpath(*parts.parts)
def copy(root, name, directory, stream, mode):
    p = target(root, name)
    if directory:
        p.mkdir(parents=True, exist_ok=True)
    else:
        p.parent.mkdir(parents=True, exist_ok=True)
        with stream, p.open('xb') as out:
            shutil.copyfileobj(stream, out)
        if mode is not None:
            p.chmod(mode & 0o755)
with tempfile.TemporaryDirectory(dir=dest) as tmp:
    root=pathlib.Path(tmp)
    if zipfile.is_zipfile(src):
        with zipfile.ZipFile(src) as archive:
            for m in archive.infolist():
                if stat.S_ISLNK(m.external_attr >> 16):
                    raise ValueError('Archive contains a symbolic link')
                copy(root,m.filename,m.is_dir(),None if m.is_dir() else archive.open(m), (m.external_attr >> 16) or None)
    else:
        with tarfile.open(src) as archive:
            for m in archive:
                if not (m.isdir() or m.isfile()):
                    raise ValueError('Archive contains an unsupported entry')
                copy(root,m.name,m.isdir(),None if m.isdir() else archive.extractfile(m), m.mode)
    entries=list(root.iterdir())
    if any(os.path.lexists(os.path.join(dest, p.name)) for p in entries):
        raise FileExistsError('Destination contains matching files')
    for p in entries:
        os.rename(p,os.path.join(dest,p.name))
`

// FlexInt accepts JSON numbers or numeric strings seamlessly.
type FlexInt int

func (f *FlexInt) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" {
		*f = 0
		return nil
	}
	if strings.HasPrefix(trimmed, "\"") {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		s = strings.TrimSpace(s)
		if s == "" {
			*f = 0
			return nil
		}
		v, err := strconv.Atoi(s)
		if err != nil {
			return fmt.Errorf("无效整数 %q", s)
		}
		*f = FlexInt(v)
		return nil
	}
	var num float64
	if err := json.Unmarshal(data, &num); err != nil {
		return err
	}
	*f = FlexInt(int(num))
	return nil
}

type ServerRecord struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Group       string `json:"group,omitempty"`
	KeyPath     string `json:"keyPath,omitempty"`
	Secret      string `json:"secret,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

type PublicServer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Group       string `json:"group,omitempty"`
	KeyPath     string `json:"keyPath,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
	HasSecret   bool   `json:"hasSecret"`
}

type ServerDraft struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Host        string  `json:"host"`
	Port        FlexInt `json:"port"`
	User        string  `json:"user"`
	Group       string  `json:"group"`
	KeyPath     string  `json:"keyPath"`
	Password    string  `json:"password"`
	ClearSecret bool    `json:"clearSecret"`
}

type ExportedServer struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Host        string `json:"host"`
	Port        int    `json:"port"`
	User        string `json:"user"`
	Group       string `json:"group"`
	KeyPath     string `json:"keyPath"`
	Password    string `json:"password"`
	Fingerprint string `json:"fingerprint"`
}

type ServerExportPayload struct {
	Version    int              `json:"version"`
	ExportedAt string           `json:"exportedAt"`
	Servers    []ExportedServer `json:"servers"`
}

type ServerExportResult struct {
	Canceled bool   `json:"canceled"`
	FilePath string `json:"filePath,omitempty"`
	Count    int    `json:"count,omitempty"`
}

type ModelProfile struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Base    string   `json:"base,omitempty"`
	Model   string   `json:"model,omitempty"`
	Options []string `json:"options,omitempty"`
	Key     string   `json:"key,omitempty"`
}

type PublicModelProfile struct {
	ID      string   `json:"id"`
	Name    string   `json:"name,omitempty"`
	Base    string   `json:"base,omitempty"`
	Model   string   `json:"model,omitempty"`
	Options []string `json:"options"`
	HasKey  bool     `json:"hasKey"`
}

type ModelDraft struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Base    string   `json:"base"`
	Model   string   `json:"model"`
	Options []string `json:"options"`
	Key     string   `json:"key"`
}

type LegacyStep struct {
	Op      string  `json:"op"`
	Source  string  `json:"source,omitempty"`
	Dest    string  `json:"dest,omitempty"`
	Lines   FlexInt `json:"lines,omitempty"`
	Command string  `json:"command,omitempty"`
}

type StepResult struct {
	Ok     bool   `json:"ok"`
	Output string `json:"output"`
}

type WorkflowPosition struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type WorkflowNode struct {
	ID       string           `json:"id"`
	Type     string           `json:"type"`
	Position WorkflowPosition `json:"position"`
	Data     map[string]any   `json:"data"`
}

type WorkflowEdge struct {
	ID           string `json:"id"`
	Source       string `json:"source"`
	SourceHandle string `json:"sourceHandle"`
	Target       string `json:"target"`
	TargetHandle string `json:"targetHandle"`
}

type Workflow struct {
	ID          string         `json:"id"`
	Version     int            `json:"version"`
	Name        string         `json:"name"`
	Description string         `json:"description"`
	ServerID    string         `json:"serverId"`
	UpdatedAt   string         `json:"updatedAt"`
	Nodes       []WorkflowNode `json:"nodes"`
	Edges       []WorkflowEdge `json:"edges"`
}

type WorkflowTraceItem struct {
	NodeID   string         `json:"nodeId"`
	Type     string         `json:"type"`
	Title    string         `json:"title"`
	Status   string         `json:"status"`
	Duration int64          `json:"duration"`
	Output   map[string]any `json:"output"`
	Error    string         `json:"error,omitempty"`
}

type HistoryItem struct {
	ID               string               `json:"id"`
	Server           string               `json:"server"`
	ServerID         string               `json:"serverId"`
	Endpoint         string               `json:"endpoint,omitempty"`
	Time             string               `json:"time"`
	Running          bool                 `json:"running"`
	Origin           string               `json:"origin"`
	Steps            *[]LegacyStep        `json:"steps,omitempty"`
	Results          *[]StepResult        `json:"results,omitempty"`
	Kind             string               `json:"kind,omitempty"`
	WorkflowID       string               `json:"workflowId,omitempty"`
	WorkflowSnapshot *Workflow            `json:"workflowSnapshot,omitempty"`
	Status           string               `json:"status,omitempty"`
	Duration         *int64               `json:"duration,omitempty"`
	Inputs           map[string]any       `json:"inputs,omitempty"`
	Trace            *[]WorkflowTraceItem `json:"trace,omitempty"`
	SkippedNodeIDs   *[]string            `json:"skippedNodeIds,omitempty"`
	FinalOutputs     map[string]any       `json:"finalOutputs,omitempty"`
	Error            string               `json:"error,omitempty"`
}

type WorkspaceState struct {
	Servers       []ServerRecord `json:"servers"`
	Model         ModelProfile   `json:"model"`
	ModelProfiles []ModelProfile `json:"modelProfiles"`
	Templates     []Workflow     `json:"templates"`
	History       []HistoryItem  `json:"history"`
	MachineCode   string         `json:"machineCode,omitempty"`
	Activation    string         `json:"activation,omitempty"`
}

type PublicWorkspaceState struct {
	Templates     []Workflow           `json:"templates"`
	History       []HistoryItem        `json:"history"`
	Servers       []PublicServer       `json:"servers"`
	ModelProfiles []PublicModelProfile `json:"modelProfiles"`
	Model         PublicModelProfile   `json:"model"`
}

type SessionSummary struct {
	ID     string       `json:"id"`
	Server PublicServer `json:"server"`
	Cwd    string       `json:"cwd"`
}

type BufferSnapshot struct {
	Text     string `json:"text"`
	Sequence int64  `json:"sequence"`
}

type FileEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
	Size int64  `json:"size"`
}

type ReadTextResult struct {
	Text    string `json:"text"`
	Version string `json:"version"`
}

type SaveTextResult struct {
	Version string `json:"version"`
	Backup  string `json:"backup"`
}

type BackupEntry struct {
	Path string `json:"path"`
	Name string `json:"name"`
}

type DownloadRecord struct {
	ID         string `json:"id"`
	Path       string `json:"path"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	Name       string `json:"name"`
	ServerName string `json:"serverName"`
	ServerID   string `json:"serverId"`
	Bytes      int64  `json:"bytes"`
	Size       int64  `json:"size"`
	Status     string `json:"status"`
	Error      string `json:"error,omitempty"`
	Time       int64  `json:"time"`
}

type TransferRecord struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	LocalPath  string `json:"localPath"`
	RemotePath string `json:"remotePath"`
	ServerName string `json:"serverName"`
	ServerID   string `json:"serverId"`
	Status     string `json:"status"`
	Bytes      int64  `json:"bytes"`
	Size       int64  `json:"size"`
	Error      string `json:"error,omitempty"`
	Time       int64  `json:"time"`
	JobID      string `json:"jobId,omitempty"`
	StepIndex  *int   `json:"stepIndex,omitempty"`
	NodeID     string `json:"nodeId,omitempty"`
}

type CancelResult struct {
	Canceled bool `json:"canceled"`
}

type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type AssistantCommandResult struct {
	Canceled bool   `json:"canceled,omitempty"`
	Output   string `json:"output"`
	ExitCode *int   `json:"exitCode"`
	Signal   string `json:"signal,omitempty"`
	Stopped  bool   `json:"stopped"`
	Duration int64  `json:"duration"`
}

type WorkflowRunRequest struct {
	Workflow  json.RawMessage `json:"workflow"`
	Inputs    map[string]any  `json:"inputs"`
	SessionID string          `json:"sessionId"`
	RunID     string          `json:"runId"`
}

type WorkflowCommandRequest struct {
	Request         string           `json:"request"`
	CurrentCommand  string           `json:"currentCommand"`
	Cwd             string           `json:"cwd"`
	Variables       []map[string]any `json:"variables"`
	WorkflowContext map[string]any   `json:"workflowContext"`
}

type PickOptions struct {
	Title string `json:"title"`
}

type PlatformInfo struct {
	Platform       string `json:"platform"`
	CustomTitleBar bool   `json:"customTitleBar"`
	WindowsTitleBar bool  `json:"windowsTitleBar"`
}

type SSHEvent struct {
	ID   string `json:"id,omitempty"`
	Kind string `json:"kind"`
	Data any    `json:"data,omitempty"`
}
