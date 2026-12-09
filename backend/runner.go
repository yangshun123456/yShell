package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/google/uuid"
)

type JobRunner struct {
	store   *Store
	sshMgr  *SSHManager
	sftpMgr *SFTPManager
	emitFn  func(SSHEvent)
}

func NewJobRunner(store *Store, sshMgr *SSHManager, sftpMgr *SFTPManager, emitFn func(SSHEvent)) *JobRunner {
	return &JobRunner{
		store:   store,
		sshMgr:  sshMgr,
		sftpMgr: sftpMgr,
		emitFn:  emitFn,
	}
}

func stepDestination(step LegacyStep) (string, error) {
	dest, err := absoluteRemotePath(step.Dest)
	if err != nil {
		return "", err
	}
	if step.Op == "upload" && strings.HasSuffix(dest, "/") {
		return path.Join(dest, filepath.Base(step.Source)), nil
	}
	return dest, nil
}

func validateLogLines(lines int) (int, error) {
	if lines < 1 || lines > 1000 {
		return 0, errors.New("日志行数应在 1 到 1000 之间")
	}
	return lines, nil
}

func validateTemplateCommand(cmd string) (string, error) {
	if strings.TrimSpace(cmd) == "" || strings.ContainsRune(cmd, 0) {
		return "", errors.New("请输入有效的自定义命令")
	}
	return strings.ReplaceAll(cmd, "\r\n", "\n"), nil
}

func (r *JobRunner) checkTemplateServer(s *SSHSession, templateID string) error {
	if templateID == "" {
		return nil
	}
	r.store.mu.RLock()
	var found *Workflow
	for i := range r.store.State.Templates {
		if r.store.State.Templates[i].ID == templateID {
			t := r.store.State.Templates[i]
			found = &t
			break
		}
	}
	r.store.mu.RUnlock()
	if found == nil {
		return errors.New("任务模板已删除，请重新选择")
	}
	if found.ServerID != "" && found.ServerID != s.Server.ID {
		return errors.New("此模板仅可在绑定的服务器上运行")
	}
	return nil
}

func (r *JobRunner) runTerminalStep(s *SSHSession, command string) (string, error) {
	s.mu.Lock()
	if s.TerminalCommand != nil {
		s.mu.Unlock()
		return "", errors.New("终端已有模板命令正在运行")
	}
	id := uuid.NewString()
	task := &terminalCommandState{
		id:   id,
		done: make(chan struct{}),
	}
	s.TerminalCommand = task
	markerSuffix := ""
	if len(s.TerminalMarker) > 1 {
		markerSuffix = s.TerminalMarker[1:]
	}
	s.mu.Unlock()

	marker := `\033` + markerSuffix + id + `:%s\007`
	line := "eval " + shellQuote(command) + "; printf " + shellQuote(marker) + " \"$?\"\r"
	if _, err := s.ShellStdin.Write([]byte(line)); err != nil {
		s.mu.Lock()
		if s.TerminalCommand == task {
			s.TerminalCommand = nil
		}
		s.mu.Unlock()
		return "", err
	}

	timer := time.NewTimer(300 * time.Second)
	defer timer.Stop()

	select {
	case <-task.done:
	case <-timer.C:
		task.finish(0, errors.New("等待终端命令完成超时，请检查终端"))
	}

	s.mu.Lock()
	if s.TerminalCommand == task {
		s.TerminalCommand = nil
	}
	s.mu.Unlock()

	if task.err != nil {
		return "", task.err
	}
	if task.status != 0 {
		out := strings.TrimSpace(task.output.String())
		if out == "" {
			out = fmt.Sprintf("远程命令失败 %d", task.status)
		}
		return "", errors.New(out)
	}
	return strings.TrimSpace(task.output.String()), nil
}

func (r *JobRunner) executeStep(s *SSHSession, step LegacyStep, jobID string, stepIndex int) (string, error) {
	switch step.Op {
	case "command":
		cmd, err := validateTemplateCommand(step.Command)
		if err != nil {
			return "", err
		}
		return r.runTerminalStep(s, cmd)
	case "tail":
		src, err := absoluteRemotePath(step.Source)
		if err != nil {
			return "", err
		}
		lines, err := validateLogLines(int(step.Lines))
		if err != nil {
			return "", err
		}
		res, err := r.sshMgr.Exec(s, fmt.Sprintf("tail -n %d -- %s", lines, shellQuote(src)), execOptions{})
		if err != nil {
			return "", err
		}
		return res.Output, nil
	case "extract":
		src, err := absoluteRemotePath(step.Source)
		if err != nil {
			return "", err
		}
		dest, err := stepDestination(step)
		if err != nil {
			return "", err
		}
		if err := r.sftpMgr.ensureRemoteDirectory(s, dest); err != nil {
			return "", err
		}
		res, err := r.sshMgr.Exec(s, "python3 -c "+shellQuote(ExtractionScript)+" "+shellQuote(src)+" "+shellQuote(dest), execOptions{})
		if err != nil {
			return "", err
		}
		return res.Output, nil
	case "upload":
		dest, err := stepDestination(step)
		if err != nil {
			return "", err
		}
		idx := stepIndex
		err = r.sftpMgr.Transfer(s, step.Source, dest, true, &transferMeta{
			jobID:     jobID,
			stepIndex: &idx,
		})
		return "", err
	case "move":
		src, err := absoluteRemotePath(step.Source)
		if err != nil {
			return "", err
		}
		dest, err := stepDestination(step)
		if err != nil {
			return "", err
		}
		exists, err := r.sftpMgr.remoteExists(s, dest)
		if err != nil {
			return "", err
		}
		if exists {
			return "", errors.New("目标文件已存在")
		}
		return "", s.SFTP.Rename(src, dest)
	default:
		return "", errors.New("未知操作")
	}
}

func (r *JobRunner) Preflight(sessionID string, steps []LegacyStep, templateID string) error {
	s, err := r.sshMgr.Get(sessionID)
	if err != nil {
		return err
	}
	if err := r.checkTemplateServer(s, templateID); err != nil {
		return err
	}

	produced := make(map[string]struct{})
	for _, st := range steps {
		if st.Op == "command" {
			if _, err := validateTemplateCommand(st.Command); err != nil {
				return err
			}
			continue
		}
		if st.Op == "upload" {
			info, err := os.Stat(st.Source)
			if !filepath.IsAbs(st.Source) || err != nil || info.IsDir() {
				return errors.New("本地源文件不可用")
			}
		} else {
			absSrc, err := absoluteRemotePath(st.Source)
			if err != nil {
				return err
			}
			if _, ok := produced[absSrc]; !ok {
				exists, err := r.sftpMgr.remoteExists(s, absSrc)
				if err != nil {
					return err
				}
				if !exists {
					return errors.New("远程源文件不存在 " + st.Source)
				}
			}
		}

		if st.Op == "tail" {
			if _, err := validateLogLines(int(st.Lines)); err != nil {
				return err
			}
			continue
		}

		dest, err := stepDestination(st)
		if err != nil {
			return err
		}
		dir := path.Dir(dest)
		if st.Op == "extract" {
			dir = dest
		}
		if err := r.sftpMgr.checkRemoteDirectory(s, dir, st.Op == "upload" || st.Op == "extract"); err != nil {
			return err
		}
		if st.Op != "extract" {
			if _, dup := produced[dest]; dup {
				return errors.New("多个步骤使用同一个目标文件 " + dest)
			}
			if st.Op == "upload" {
				if _, err := r.sftpMgr.uploadTarget(s, dest); err != nil {
					return err
				}
			} else {
				exists, err := r.sftpMgr.remoteExists(s, dest)
				if err != nil {
					return err
				}
				if exists {
					return errors.New("目标文件已存在 " + dest)
				}
			}
			produced[dest] = struct{}{}
		}
	}
	return nil
}

func (r *JobRunner) Run(sessionID string, steps []LegacyStep, retryID, origin, templateID string) error {
	s, err := r.sshMgr.Get(sessionID)
	if err != nil {
		return err
	}
	if err := r.checkTemplateServer(s, templateID); err != nil {
		return err
	}

	endpoint := fmt.Sprintf("%s:%d/%s", s.Server.Host, s.Server.Port, s.Server.User)

	r.store.mu.Lock()
	var job *HistoryItem
	var jobIdx = -1
	if retryID != "" {
		for i := range r.store.State.History {
			if r.store.State.History[i].ID == retryID {
				jobIdx = i
				break
			}
		}
		if jobIdx < 0 {
			r.store.mu.Unlock()
			return errors.New("该任务已不在运行历史中")
		}
		existing := &r.store.State.History[jobIdx]
		if existing.Running {
			r.store.mu.Unlock()
			return errors.New("任务正在运行")
		}
		if existing.ServerID != s.Server.ID || existing.Endpoint != endpoint {
			r.store.mu.Unlock()
			return errors.New("请切换到原服务器配置再重试")
		}
		existing.Running = true
		if existing.Steps == nil {
			cp := append([]LegacyStep(nil), steps...)
			existing.Steps = &cp
		}
		if existing.Results == nil {
			empty := []StepResult{}
			existing.Results = &empty
		}
		job = existing
	} else {
		cpSteps := append([]LegacyStep(nil), steps...)
		emptyRes := []StepResult{}
		newJob := HistoryItem{
			ID:       uuid.NewString(),
			Server:   s.Server.Name,
			Origin:   origin,
			ServerID: s.Server.ID,
			Endpoint: endpoint,
			Time:     time.Now().UTC().Format(time.RFC3339Nano),
			Running:  true,
			Steps:    &cpSteps,
			Results:  &emptyRes,
		}
		r.store.State.History = append([]HistoryItem{newJob}, r.store.State.History...)
		r.store.State.History = trimHistoryLocked(r.store.State.History)
		job = &r.store.State.History[0]
	}

	jobID := job.ID
	snapshot := *job
	r.store.mu.Unlock()

	emitJob := func(h HistoryItem) {
		if r.emitFn != nil {
			r.emitFn(SSHEvent{ID: s.ID, Kind: "job", Data: h})
		}
	}
	emitJob(snapshot)

	defer func() {
		r.store.mu.Lock()
		var finalCopy HistoryItem
		for i := range r.store.State.History {
			if r.store.State.History[i].ID == jobID {
				r.store.State.History[i].Running = false
				finalCopy = r.store.State.History[i]
				break
			}
		}
		r.store.State.History = trimHistoryLocked(r.store.State.History)
		r.store.mu.Unlock()

		if finalCopy.ID != "" {
			emitJob(finalCopy)
		}
		_ = r.store.Save()
	}()

	if err := r.store.Save(); err != nil {
		return err
	}

	stepList := *snapshot.Steps
	for i := 0; i < len(stepList); i++ {
		r.store.mu.RLock()
		alreadyOk := false
		for idx := range r.store.State.History {
			if r.store.State.History[idx].ID == jobID && r.store.State.History[idx].Results != nil {
				resSlice := *r.store.State.History[idx].Results
				if i < len(resSlice) && resSlice[i].Ok {
					alreadyOk = true
				}
				break
			}
		}
		r.store.mu.RUnlock()
		if alreadyOk {
			continue
		}

		out, stepErr := r.executeStep(s, stepList[i], jobID, i)
		stepRes := StepResult{Ok: stepErr == nil, Output: out}
		if stepErr != nil {
			stepRes.Output = stepErr.Error()
		}

		r.store.mu.Lock()
		var updatedCopy HistoryItem
		for idx := range r.store.State.History {
			if r.store.State.History[idx].ID == jobID {
				if r.store.State.History[idx].Results == nil {
					empty := []StepResult{}
					r.store.State.History[idx].Results = &empty
				}
				resPtr := r.store.State.History[idx].Results
				for len(*resPtr) <= i {
					*resPtr = append(*resPtr, StepResult{})
				}
				(*resPtr)[i] = stepRes
				updatedCopy = r.store.State.History[idx]
				break
			}
		}
		r.store.mu.Unlock()

		if updatedCopy.ID != "" {
			emitJob(updatedCopy)
		}
		_ = r.store.Save()
		if !stepRes.Ok {
			break
		}
	}

	return nil
}

func (r *JobRunner) TemplateSave(raw json.RawMessage) (Workflow, error) {
	var probe struct {
		ID       string       `json:"id"`
		Name     string       `json:"name"`
		ServerID string       `json:"serverId"`
		Nodes    []any        `json:"nodes"`
		Steps    []LegacyStep `json:"steps"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return Workflow{}, errors.New("工作流格式无效")
	}

	r.store.mu.RLock()
	serversCopy := append([]ServerRecord(nil), r.store.State.Servers...)
	r.store.mu.RUnlock()

	var normalized Workflow
	if probe.Nodes != nil {
		wf, ok := MigrateLegacyTemplateJSON(raw)
		if !ok {
			return Workflow{}, errors.New("工作流格式无效")
		}
		hasServer := false
		for _, srv := range serversCopy {
			if srv.ID == wf.ServerID {
				hasServer = true
				break
			}
		}
		if wf.ServerID == "" || !hasServer {
			return Workflow{}, errors.New("工作流必须绑定有效的服务器")
		}
		if err := ValidateWorkflow(wf, serversCopy); err != nil {
			return Workflow{}, err
		}
		wf.UpdatedAt = time.Now().UTC().Format(time.RFC3339Nano)
		normalized = wf
	} else {
		if probe.ServerID != "" {
			hasServer := false
			for _, srv := range serversCopy {
				if srv.ID == probe.ServerID {
					hasServer = true
					break
				}
			}
			if !hasServer {
				return Workflow{}, errors.New("请选择有效的绑定服务器")
			}
		}
		for _, st := range probe.Steps {
			if st.Op == "command" {
				if _, err := validateTemplateCommand(st.Command); err != nil {
					return Workflow{}, err
				}
			}
		}
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		if m == nil {
			m = map[string]any{}
		}
		if id, _ := m["id"].(string); id == "" {
			m["id"] = uuid.NewString()
		}
		rawWithID, _ := json.Marshal(m)
		wf, ok := MigrateLegacyTemplateJSON(rawWithID)
		if !ok {
			return Workflow{}, errors.New("任务模板格式无效")
		}
		normalized = wf
	}

	r.store.mu.Lock()
	next := make([]Workflow, 0, len(r.store.State.Templates)+1)
	for _, existing := range r.store.State.Templates {
		if existing.ID != normalized.ID {
			next = append(next, existing)
		}
	}
	next = append(next, normalized)
	r.store.State.Templates = next
	r.store.mu.Unlock()

	if err := r.store.Save(); err != nil {
		return Workflow{}, err
	}
	return normalized, nil
}

func (r *JobRunner) TemplateDelete(id string) error {
	r.store.mu.Lock()
	next := make([]Workflow, 0, len(r.store.State.Templates))
	for _, existing := range r.store.State.Templates {
		if existing.ID != id {
			next = append(next, existing)
		}
	}
	r.store.State.Templates = next
	r.store.mu.Unlock()
	return r.store.Save()
}
