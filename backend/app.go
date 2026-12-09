package backend

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	wailsRuntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

type App struct {
	ctx        context.Context
	store      *Store
	box        *SecretBox
	activation *ActivationService
	sshMgr     *SSHManager
	sftpMgr    *SFTPManager
	modelSvc   *ModelService
	runner     *JobRunner
	wfEngine   *WorkflowEngine
	quitting   atomic.Bool
}

func NewApp() *App {
	return &App{}
}

func (a *App) emitEvent(ev SSHEvent) {
	if a.ctx == nil {
		return
	}
	wailsRuntime.EventsEmit(a.ctx, "ssh:event", ev)
}

func (a *App) confirmDialog(title, detail, confirmLabel string) bool {
	if a.ctx == nil {
		return false
	}
	msg := title
	if detail != "" {
		msg = title + "\n\n" + detail
	}
	choice, err := wailsRuntime.MessageDialog(a.ctx, wailsRuntime.MessageDialogOptions{
		Type:          wailsRuntime.QuestionDialog,
		Title:         title,
		Message:       msg,
		Buttons:       []string{"取消", confirmLabel},
		DefaultButton: "取消",
		CancelButton:  "取消",
	})
	if err != nil {
		return false
	}
	return choice == confirmLabel || choice == "Yes"
}

func (a *App) pickSaveDialog(defaultName string) (string, bool) {
	if a.ctx == nil {
		return "", false
	}
	p, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		DefaultFilename: defaultName,
	})
	if err != nil || p == "" {
		return "", false
	}
	return p, true
}

func (a *App) Startup(ctx context.Context) {
	a.ctx = ctx

	dataDir, err := ResolveDataDir()
	if err != nil {
		wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
			Type:    wailsRuntime.ErrorDialog,
			Title:   "启动失败",
			Message: err.Error(),
		})
		return
	}
	a.store = NewStore(dataDir)
	if err := a.store.Load(); err != nil {
		wailsRuntime.MessageDialog(ctx, wailsRuntime.MessageDialogOptions{
			Type:    wailsRuntime.ErrorDialog,
			Title:   "启动失败",
			Message: err.Error(),
		})
		return
	}

	a.box = NewSecretBox(dataDir)
	a.activation = NewActivationService(a.store, a.box)
	a.modelSvc = NewModelService(a.store, a.box)
	a.sshMgr = NewSSHManager(a.emitEvent, a.confirmDialog)
	a.sftpMgr = NewSFTPManager(a.sshMgr, a.emitEvent, a.confirmDialog, a.pickSaveDialog)
	a.runner = NewJobRunner(a.store, a.sshMgr, a.sftpMgr, a.emitEvent)

	a.wfEngine = NewWorkflowEngine(WorkflowDeps{
		Exec: func(session *SSHSession, command string, opts execOptions) (execResult, error) {
			return a.sshMgr.Exec(session, command, opts)
		},
		Transfer: func(session *SSHSession, source, dest string, upload bool, meta *transferMeta) error {
			return a.sftpMgr.Transfer(session, source, dest, upload, meta)
		},
		Exists: func(session *SSHSession, remotePath string) (bool, error) {
			return a.sftpMgr.remoteExists(session, remotePath)
		},
		EnsureRemoteDir: func(session *SSHSession, dir string) error {
			return a.sftpMgr.ensureRemoteDirectory(session, dir)
		},
		RenameRemote: func(session *SSHSession, src, dest string) error {
			return session.SFTP.Rename(src, dest)
		},
		TerminalOutput: func(session *SSHSession, text string) {
			a.sshMgr.terminalOutput(session, text)
		},
		WriteShellCR: func(session *SSHSession) {
			session.mu.Lock()
			stdin := session.ShellStdin
			hasCmd := session.TerminalCommand != nil
			session.mu.Unlock()
			if stdin != nil && !hasCmd {
				_, _ = stdin.Write([]byte("\r"))
			} else {
				a.sshMgr.terminalOutput(session, "\r\n")
			}
		},
		CallModel: func(messages []ChatMessage, modelOverride string) (string, error) {
			return a.modelSvc.CallModelWithOverride(messages, modelOverride)
		},
	})

	a.sshMgr.onSessClose = func(sessionID string) {
		a.wfEngine.StopSessionWorkflows(sessionID)
	}
}

func (a *App) BeforeClose(ctx context.Context) (prevent bool) {
	if a.quitting.Swap(true) {
		return false
	}
	if a.wfEngine != nil {
		a.wfEngine.StopOwnerWorkflows()
	}
	if a.sftpMgr != nil {
		a.sftpMgr.CancelAllDownloads()
	}
	if a.sshMgr != nil {
		a.sshMgr.CloseAll()
	}
	if a.store != nil {
		_ = a.store.Save()
	}
	return false
}

func (a *App) Shutdown(ctx context.Context) {}

func (a *App) guard(requireActivation bool) error {
	if a.quitting.Load() {
		return errors.New("应用正在退出")
	}
	if a.store == nil || a.activation == nil {
		return errors.New("应用尚未初始化完成")
	}
	if requireActivation && !a.activation.Status() {
		return errors.New("请先验证卡密")
	}
	return nil
}

func (a *App) PlatformInfo() PlatformInfo {
	return PlatformInfo{
		Platform:        goruntime.GOOS,
		CustomTitleBar:  goruntime.GOOS == "darwin" || goruntime.GOOS == "windows",
		WindowsTitleBar: goruntime.GOOS == "windows",
	}
}

func (a *App) ActivationStatus() bool {
	if a.activation == nil {
		return false
	}
	return a.activation.Status()
}

func (a *App) Activate(value string) error {
	if err := a.guard(false); err != nil {
		return err
	}
	return a.activation.Activate(value)
}

func (a *App) State() (PublicWorkspaceState, error) {
	if err := a.guard(true); err != nil {
		return PublicWorkspaceState{}, err
	}
	return a.store.PublicState(), nil
}

func (a *App) ServerSave(draft ServerDraft) error {
	if err := a.guard(true); err != nil {
		return err
	}
	name := strings.TrimSpace(draft.Name)
	host := strings.TrimSpace(draft.Host)
	user := strings.TrimSpace(draft.User)
	port := int(draft.Port)
	if name == "" || host == "" || user == "" || port < 1 || port > 65535 {
		return errors.New("请填写名称、主机、用户名和有效端口")
	}

	a.store.mu.Lock()
	var old *ServerRecord
	for i := range a.store.State.Servers {
		if a.store.State.Servers[i].ID == draft.ID {
			cp := a.store.State.Servers[i]
			old = &cp
			break
		}
	}

	sameHost := old != nil && old.Host == host && old.Port == port
	a.sshMgr.mu.RLock()
	tested, hasTested := a.sshMgr.testedHosts["default"]
	a.sshMgr.mu.RUnlock()
	testedFP := ""
	if hasTested && tested.host == host && tested.port == port {
		testedFP = tested.fingerprint
	}

	keepOldSecret := !draft.ClearSecret && sameHost && old != nil && old.User == user && old.KeyPath == draft.KeyPath
	var secret string
	if draft.Password != "" {
		var err error
		secret, err = a.box.Seal(draft.Password)
		if err != nil {
			a.store.mu.Unlock()
			return err
		}
	} else if keepOldSecret {
		secret = old.Secret
	}

	id := draft.ID
	if old != nil {
		id = old.ID
	} else if id == "" {
		id = uuid.NewString()
	}

	fingerprint := ""
	if sameHost && old != nil && old.Fingerprint != "" {
		fingerprint = old.Fingerprint
	} else {
		fingerprint = testedFP
	}

	entry := ServerRecord{
		ID:          id,
		Name:        name,
		Host:        host,
		Port:        port,
		User:        user,
		Group:       draft.Group,
		KeyPath:     draft.KeyPath,
		Secret:      secret,
		Fingerprint: fingerprint,
	}

	replaced := false
	for i := range a.store.State.Servers {
		if a.store.State.Servers[i].ID == entry.ID {
			a.store.State.Servers[i] = entry
			replaced = true
			break
		}
	}
	if !replaced {
		a.store.State.Servers = append(a.store.State.Servers, entry)
	}
	a.store.mu.Unlock()
	return a.store.Save()
}

func (a *App) ServerSecret(id string) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	a.store.mu.RLock()
	var srv *ServerRecord
	for i := range a.store.State.Servers {
		if a.store.State.Servers[i].ID == id {
			cp := a.store.State.Servers[i]
			srv = &cp
			break
		}
	}
	a.store.mu.RUnlock()
	if srv == nil || srv.Secret == "" {
		return "", nil
	}
	msg := "无法读取已保存的 SSH 密码，请重新填写并保存。"
	if srv.KeyPath != "" {
		msg = "无法读取已保存的私钥口令，请重新填写并保存。"
	}
	return a.box.Open(srv.Secret, msg)
}

func (a *App) ServerTest(draft ServerDraft) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.sshMgr.TestServer(a.store, a.box, draft)
}

func (a *App) ServerDelete(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	a.store.mu.Lock()
	next := make([]ServerRecord, 0, len(a.store.State.Servers))
	for _, s := range a.store.State.Servers {
		if s.ID != id {
			next = append(next, s)
		}
	}
	a.store.State.Servers = next
	a.store.mu.Unlock()
	return a.store.Save()
}

func (a *App) ServerExport() (ServerExportResult, error) {
	if err := a.guard(true); err != nil {
		return ServerExportResult{}, err
	}
	a.store.mu.RLock()
	serversCopy := append([]ServerRecord(nil), a.store.State.Servers...)
	a.store.mu.RUnlock()

	payload, err := BuildServerExportPayload(serversCopy, a.box.Open)
	if err != nil {
		return ServerExportResult{}, err
	}

	dateStr := time.Now().Format("2006-01-02")
	filePath, err := wailsRuntime.SaveFileDialog(a.ctx, wailsRuntime.SaveDialogOptions{
		Title:           "导出全部服务器配置",
		DefaultFilename: fmt.Sprintf("yshell-servers-%s.json", dateStr),
		Filters:         []wailsRuntime.FileFilter{{DisplayName: "JSON 配置文件", Pattern: "*.json"}},
	})
	if err != nil || filePath == "" || a.quitting.Load() {
		return ServerExportResult{Canceled: true}, nil
	}

	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return ServerExportResult{}, err
	}
	tmpPath := filePath + ".tmp-" + uuid.NewString()
	if err := os.WriteFile(tmpPath, data, 0o600); err != nil {
		_ = os.Remove(tmpPath)
		return ServerExportResult{}, err
	}
	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath)
		return ServerExportResult{}, err
	}
	return ServerExportResult{
		Canceled: false,
		FilePath: filePath,
		Count:    len(payload.Servers),
	}, nil
}

func (a *App) ModelKey(id string) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.ModelKey(id)
}

func (a *App) ModelSave(draft ModelDraft) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.modelSvc.ModelSave(draft)
}

func (a *App) ModelProfileSelect(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.modelSvc.ModelProfileSelect(id)
}

func (a *App) ModelSelect(name string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.modelSvc.ModelSelect(name)
}

func (a *App) ModelList(draft *ModelDraft) ([]string, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.modelSvc.ModelList(draft)
}

func (a *App) ModelTest(draft *ModelDraft) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.ModelTest(draft)
}

func (a *App) Chat(messages []ChatMessage) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.Chat(messages)
}

func (a *App) GenerateTemplate(request string) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.GenerateTemplate(request)
}

func (a *App) Plan(ctxData json.RawMessage) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	var parsed any
	if len(ctxData) > 0 {
		_ = json.Unmarshal(ctxData, &parsed)
	}
	return a.modelSvc.Plan(parsed)
}

func (a *App) Analyze(excerpt string) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.Analyze(excerpt)
}

func (a *App) AnalyzeCommand(question, command, output string) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	return a.modelSvc.AnalyzeCommand(question, command, output)
}

func (a *App) DeploymentStep(id, goal string, steps []any) (map[string]any, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.modelSvc.DeploymentStep(a.sshMgr, id, goal, steps)
}

func (a *App) RunAssistantCommand(id, command, approvalMode string, confirmed bool) (AssistantCommandResult, error) {
	if err := a.guard(true); err != nil {
		return AssistantCommandResult{}, err
	}
	return a.sshMgr.RunAssistantCommand(id, command, approvalMode, confirmed)
}

func (a *App) ApproveAssistantCommand(id, token string, accepted bool) (bool, error) {
	if err := a.guard(true); err != nil {
		return false, err
	}
	return a.sshMgr.ApproveAssistantCommand(id, token, accepted)
}

func (a *App) StopAssistantCommand(id string) (bool, error) {
	if err := a.guard(true); err != nil {
		return false, err
	}
	return a.sshMgr.StopAssistantCommand(id)
}

func (a *App) NotifyTaskComplete(id, title, body string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	if _, err := a.sshMgr.Get(id); err != nil {
		return err
	}
	if strings.TrimSpace(title) == "" || strings.TrimSpace(body) == "" {
		return errors.New("无效任务通知")
	}
	SendDesktopNotification(title, body)
	return nil
}

func (a *App) Pick(options PickOptions) (string, error) {
	if err := a.guard(true); err != nil {
		return "", err
	}
	title := options.Title
	if title == "" {
		title = "选择文件"
	}
	return wailsRuntime.OpenFileDialog(a.ctx, wailsRuntime.OpenDialogOptions{
		Title: title,
	})
}

func (a *App) Connect(id string) (SessionSummary, error) {
	if err := a.guard(true); err != nil {
		return SessionSummary{}, err
	}
	return a.sshMgr.Connect(a.store, a.box, id)
}

func (a *App) Attach(id string) (SessionSummary, error) {
	if err := a.guard(true); err != nil {
		return SessionSummary{}, err
	}
	return a.sshMgr.Attach(id)
}

func (a *App) Buffer(id string) (BufferSnapshot, error) {
	if err := a.guard(true); err != nil {
		return BufferSnapshot{}, err
	}
	return a.sshMgr.Buffer(id)
}

func (a *App) Write(id, data string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.sshMgr.Write(id, data)
}

func (a *App) Resize(id string, cols, rows int) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.sshMgr.Resize(id, cols, rows)
}

func (a *App) Detach(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return errors.New("轻量版暂不支持独立弹出窗口")
}

func (a *App) Close(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	s, err := a.sshMgr.Get(id)
	if err != nil {
		return err
	}
	a.sshMgr.CloseSession(s)
	return nil
}

func (a *App) List(id, dir string) ([]FileEntry, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.sftpMgr.List(id, dir)
}

func (a *App) File(id, action, src string, dest json.RawMessage) (any, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	var destVal any
	if len(dest) > 0 {
		_ = json.Unmarshal(dest, &destVal)
	}
	return a.sftpMgr.File(id, action, src, destVal)
}

func (a *App) Downloads() ([]DownloadRecord, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.sftpMgr.Downloads(), nil
}

func (a *App) RevealDownload(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.sftpMgr.RevealDownload(id)
}

func (a *App) Cancel(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	a.sftpMgr.Cancel(id)
	return nil
}

func (a *App) TemplateSave(raw json.RawMessage) (Workflow, error) {
	if err := a.guard(true); err != nil {
		return Workflow{}, err
	}
	return a.runner.TemplateSave(raw)
}

func (a *App) TemplateDelete(id string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.runner.TemplateDelete(id)
}

func (a *App) Preflight(id string, steps []LegacyStep, templateID string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.runner.Preflight(id, steps, templateID)
}

func (a *App) Run(id string, steps []LegacyStep, retryID, origin, templateID string) error {
	if err := a.guard(true); err != nil {
		return err
	}
	return a.runner.Run(id, steps, retryID, origin, templateID)
}

func (a *App) WorkflowRun(req WorkflowRunRequest) (HistoryItem, error) {
	if err := a.guard(true); err != nil {
		return HistoryItem{}, err
	}
	wf, ok := MigrateLegacyTemplateJSON(req.Workflow)
	if !ok {
		return HistoryItem{}, errors.New("工作流格式无效")
	}

	var session *SSHSession
	if req.SessionID != "" {
		var err error
		session, err = a.sshMgr.Get(req.SessionID)
		if err != nil {
			return HistoryItem{}, err
		}
	}

	actualRunID := req.RunID
	if actualRunID == "" {
		actualRunID = uuid.NewString()
	}

	record, err := a.wfEngine.RunWorkflow(WorkflowExecuteOptions{
		RunID:    actualRunID,
		Workflow: wf,
		Inputs:   req.Inputs,
		Session:  session,
		Emit: func(payload map[string]any) {
			if payload["kind"] == "run-start" {
				serverName := "本地 / 无需服务器"
				serverID := ""
				if session != nil {
					serverName = session.Server.Name
					serverID = session.Server.ID
				}
				emptyTrace := []WorkflowTraceItem{}
				historyItem := HistoryItem{
					ID:           actualRunID,
					Kind:         "workflow",
					WorkflowID:   asString(payload["workflowId"]),
					Origin:       "工作流 / " + asString(payload["workflowName"]),
					Server:       serverName,
					ServerID:     serverID,
					Time:         asString(payload["startedAt"]),
					Running:      true,
					Status:       "running",
					Inputs:       req.Inputs,
					Trace:        &emptyTrace,
					FinalOutputs: map[string]any{},
				}
				a.store.mu.Lock()
				a.store.State.History = append([]HistoryItem{historyItem}, a.store.State.History...)
				a.store.State.History = trimHistoryLocked(a.store.State.History)
				a.store.mu.Unlock()
				go func() { _ = a.store.Save() }()
			}
			var sessID string
			if session != nil {
				sessID = session.ID
			}
			a.emitEvent(SSHEvent{ID: sessID, Kind: "workflow-event", Data: payload})
		},
	})
	if err != nil {
		return HistoryItem{}, err
	}

	record.Running = false
	a.store.mu.Lock()
	idx := -1
	for i := range a.store.State.History {
		if a.store.State.History[i].ID == actualRunID {
			idx = i
			break
		}
	}
	if idx >= 0 {
		a.store.State.History[idx] = record
	} else {
		a.store.State.History = append([]HistoryItem{record}, a.store.State.History...)
	}
	a.store.State.History = trimHistoryLocked(a.store.State.History)
	a.store.mu.Unlock()

	if err := a.store.Save(); err != nil {
		return HistoryItem{}, err
	}
	return record, nil
}

func (a *App) WorkflowStop(runID string) (bool, error) {
	if err := a.guard(true); err != nil {
		return false, err
	}
	return a.wfEngine.StopWorkflow(runID), nil
}

func (a *App) WorkflowApprove(runID, token string, approved bool) (bool, error) {
	if err := a.guard(true); err != nil {
		return false, err
	}
	return a.wfEngine.ApproveWorkflow(runID, token, approved)
}

func (a *App) WorkflowGenerate(request string) (map[string]any, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.wfEngine.GenerateWorkflowFromPrompt(request)
}

func (a *App) WorkflowGenerateCommand(req WorkflowCommandRequest) (map[string]any, error) {
	if err := a.guard(true); err != nil {
		return nil, err
	}
	return a.wfEngine.GenerateCommandFromPrompt(req)
}

// Keep unused imports clean across build targets.
var _ = filepath.Join
