package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Store struct {
	mu       sync.RWMutex
	saveMu   sync.Mutex
	filePath string
	dataDir  string
	State    WorkspaceState
}

func ResolveDataDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	switch runtime.GOOS {
	case "darwin":
		return filepath.Join(home, "Library", "Application Support", "yoyong-ssh"), nil
	case "windows":
		appData := os.Getenv("APPDATA")
		if appData == "" {
			appData = filepath.Join(home, "AppData", "Roaming")
		}
		return filepath.Join(appData, "yoyong-ssh"), nil
	default:
		cfg := os.Getenv("XDG_CONFIG_HOME")
		if cfg == "" {
			cfg = filepath.Join(home, ".config")
		}
		return filepath.Join(cfg, "yoyong-ssh"), nil
	}
}

func NewStore(dataDir string) *Store {
	return &Store{
		dataDir:  dataDir,
		filePath: filepath.Join(dataDir, "workspace.json"),
		State:    defaultWorkspaceState(),
	}
}

func defaultWorkspaceState() WorkspaceState {
	return WorkspaceState{
		Servers:       []ServerRecord{},
		Model:         ModelProfile{},
		ModelProfiles: []ModelProfile{},
		Templates:     []Workflow{},
		History:       []HistoryItem{},
	}
}

func (s *Store) MigrateLegacyMacStoreIfNeeded() {
	if runtime.GOOS != "darwin" {
		return
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return
	}
	appSupport := filepath.Join(home, "Library", "Application Support")
	s.migrateLegacyFromDirs([]string{
		filepath.Join(appSupport, "有用小铺 · 服务器工作台"),
		filepath.Join(appSupport, "有用小铺 SSH"),
	})
}

func (s *Store) migrateLegacyFromDirs(legacyDirs []string) {
	if _, err := os.Stat(s.filePath); err == nil {
		return
	}
	var srcPath string
	for _, dir := range legacyDirs {
		candidate := filepath.Join(dir, "workspace.json")
		info, err := os.Stat(candidate)
		if err == nil && !info.IsDir() {
			srcPath = candidate
			break
		}
	}
	if srcPath == "" {
		return
	}
	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return
	}
	defer in.Close()
	out, err := os.OpenFile(s.filePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	_, _ = io.Copy(out, in)
	_ = out.Close()
}

func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.MigrateLegacyMacStoreIfNeeded()
	defaults := defaultWorkspaceState()

	contents, err := os.ReadFile(s.filePath)
	if err != nil {
		if os.IsNotExist(err) {
			s.State = defaults
			return nil
		}
		return err
	}

	var raw map[string]json.RawMessage
	if err := json.Unmarshal(contents, &raw); err != nil || raw == nil {
		broken := s.filePath + ".broken-" + uuid.NewString()
		_ = os.Rename(s.filePath, broken)
		s.State = defaults
		return nil
	}

	var parsed WorkspaceState
	if err := json.Unmarshal(contents, &parsed); err != nil {
		broken := s.filePath + ".broken-" + uuid.NewString()
		_ = os.Rename(s.filePath, broken)
		s.State = defaults
		return nil
	}

	if parsed.Servers == nil {
		parsed.Servers = []ServerRecord{}
	}
	if parsed.ModelProfiles == nil {
		parsed.ModelProfiles = []ModelProfile{}
	}

	// Migrate templates cleanly.
	var rawTemplates []json.RawMessage
	if tRaw, ok := raw["templates"]; ok {
		_ = json.Unmarshal(tRaw, &rawTemplates)
	}
	migratedTemplates := make([]Workflow, 0, len(rawTemplates))
	for _, rt := range rawTemplates {
		wf, ok := MigrateLegacyTemplateJSON(rt)
		if ok {
			migratedTemplates = append(migratedTemplates, wf)
		}
	}
	parsed.Templates = migratedTemplates

	// Filter & cap history up to 100 entries.
	validHistory := make([]HistoryItem, 0, len(parsed.History))
	for _, item := range parsed.History {
		if item.Kind == "workflow" || (item.Steps != nil && item.Results != nil) {
			item.Running = false
			validHistory = append(validHistory, item)
			if len(validHistory) >= 100 {
				break
			}
		}
	}
	parsed.History = validHistory

	// Normalize machineCode format (32 uppercase hex).
	if len(parsed.MachineCode) != 32 || !isUpperHex(parsed.MachineCode) {
		parsed.MachineCode = ""
	}

	// Backfill model profile list if legacy single model exists.
	if len(parsed.ModelProfiles) == 0 && parsed.Model.Base != "" {
		parsed.Model.ID = uuid.NewString()
		if parsed.Model.Name == "" {
			parsed.Model.Name = "默认配置"
		}
		parsed.ModelProfiles = append(parsed.ModelProfiles, parsed.Model)
	}
	if len(parsed.ModelProfiles) > 0 {
		found := false
		for _, p := range parsed.ModelProfiles {
			if p.ID == parsed.Model.ID {
				parsed.Model = p
				found = true
				break
			}
		}
		if !found {
			parsed.Model = parsed.ModelProfiles[0]
		}
	}

	s.State = parsed
	return nil
}

func isUpperHex(str string) bool {
	for i := 0; i < len(str); i++ {
		c := str[i]
		if !((c >= '0' && c <= '9') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return len(str) > 0
}

func (s *Store) Save() error {
	s.saveMu.Lock()
	defer s.saveMu.Unlock()

	s.mu.RLock()
	snapshot, err := json.Marshal(s.State)
	s.mu.RUnlock()
	if err != nil {
		return err
	}

	if err := os.MkdirAll(s.dataDir, 0o700); err != nil {
		return err
	}
	tmpPath := s.filePath + ".tmp"
	if err := os.WriteFile(tmpPath, snapshot, 0o600); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.filePath)
}

func ToPublicServer(srv ServerRecord) PublicServer {
	return PublicServer{
		ID:          srv.ID,
		Name:        srv.Name,
		Host:        srv.Host,
		Port:        srv.Port,
		User:        srv.User,
		Group:       srv.Group,
		KeyPath:     srv.KeyPath,
		Fingerprint: srv.Fingerprint,
		HasSecret:   srv.Secret != "",
	}
}

func ToPublicModelProfile(m ModelProfile) PublicModelProfile {
	opts := m.Options
	if opts == nil {
		opts = []string{}
	}
	return PublicModelProfile{
		ID:      m.ID,
		Name:    m.Name,
		Base:    m.Base,
		Model:   m.Model,
		Options: append([]string(nil), opts...),
		HasKey:  m.Key != "",
	}
}

func (s *Store) PublicState() PublicWorkspaceState {
	s.mu.RLock()
	defer s.mu.RUnlock()

	servers := make([]PublicServer, 0, len(s.State.Servers))
	for _, srv := range s.State.Servers {
		servers = append(servers, ToPublicServer(srv))
	}
	profiles := make([]PublicModelProfile, 0, len(s.State.ModelProfiles))
	for _, p := range s.State.ModelProfiles {
		profiles = append(profiles, ToPublicModelProfile(p))
	}
	templates := make([]Workflow, len(s.State.Templates))
	copy(templates, s.State.Templates)
	history := make([]HistoryItem, len(s.State.History))
	copy(history, s.State.History)

	return PublicWorkspaceState{
		Templates:     templates,
		History:       history,
		Servers:       servers,
		ModelProfiles: profiles,
		Model:         ToPublicModelProfile(s.State.Model),
	}
}

func BuildServerExportPayload(servers []ServerRecord, decrypt func(cipherText, recoveryMessage string) (string, error)) (ServerExportPayload, error) {
	if len(servers) == 0 {
		return ServerExportPayload{}, errors.New("暂无可导出的服务器配置")
	}
	out := make([]ExportedServer, 0, len(servers))
	for _, srv := range servers {
		password := ""
		if srv.Secret != "" {
			kindLabel := " SSH 密码"
			if srv.KeyPath != "" {
				kindLabel = "私钥口令"
			}
			label := srv.Name
			if label == "" {
				label = srv.Host
			}
			if label == "" {
				label = srv.ID
			}
			msg := fmt.Sprintf("无法读取服务器「%s」的已保存%s，请编辑并重新保存后再导出。", label, kindLabel)
			plain, err := decrypt(srv.Secret, msg)
			if err != nil {
				return ServerExportPayload{}, err
			}
			password = plain
		}
		out = append(out, ExportedServer{
			ID:          srv.ID,
			Name:        srv.Name,
			Host:        srv.Host,
			Port:        srv.Port,
			User:        srv.User,
			Group:       srv.Group,
			KeyPath:     srv.KeyPath,
			Password:    password,
			Fingerprint: srv.Fingerprint,
		})
	}
	return ServerExportPayload{
		Version:    1,
		ExportedAt: time.Now().UTC().Format(time.RFC3339Nano),
		Servers:    out,
	}, nil
}

func trimHistoryLocked(history []HistoryItem) []HistoryItem {
	out := make([]HistoryItem, 0, len(history))
	for i, item := range history {
		if i < 100 || item.Running {
			out = append(out, item)
		}
	}
	return out
}
