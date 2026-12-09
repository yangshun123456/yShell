package backend

import (
	"errors"
	"os/exec"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

var dangerousCommandRe = regexp.MustCompile(`(?i)(?:^|[;&|()\x60]\s*|\b(?:then|do|sudo|env|command|exec|xargs)\s+)(?:sudo\s+(?:-\S+\s+)*|command\s+|exec\s+)?(?:\/(?:[^\s/]+\/)*|["'])*(?:rm|rmdir|unlink|shred)(?:["']|\s|$)|\bfind\s[^;&|]*\s-delete\b|(?:^|[;&|()]\s*|\bsudo\s+)docker\s+(?:(?:container|image|volume|network|system|builder)\s+)?(?:rm|rmi|prune)\b|(?:^|[;&|()]\s*|\bsudo\s+)git\s+clean\b|\b(?:os\.(?:remove|unlink|rmdir)|shutil\.rmtree|fs\.(?:unlink|rm|rmdir)(?:Sync)?)\s*\(`)

func IsSingleLineCommand(cmd string) bool {
	if strings.TrimSpace(cmd) == "" {
		return false
	}
	for _, r := range cmd {
		if (r >= 0x00 && r <= 0x1f) || (r >= 0x7f && r <= 0x9f) || r == '\u2028' || r == '\u2029' {
			return false
		}
	}
	return true
}

func IsRiskyCommand(cmd string) bool {
	return dangerousCommandRe.MatchString(cmd)
}

func (m *SSHManager) RunAssistantCommand(id, command, approvalMode string, confirmed bool) (AssistantCommandResult, error) {
	session, err := m.Get(id)
	if err != nil {
		return AssistantCommandResult{}, err
	}
	if !IsSingleLineCommand(command) {
		return AssistantCommandResult{}, errors.New("请输入一条有效的单行命令")
	}

	session.mu.Lock()
	if session.AssistantRun != nil {
		session.mu.Unlock()
		return AssistantCommandResult{}, errors.New("已有命令正在执行")
	}
	run := &assistantRunState{}
	session.AssistantRun = run
	shellCwd := session.ShellCwd
	session.mu.Unlock()

	risk := IsRiskyCommand(command)
	started := time.Now()
	echoed := false

	defer func() {
		session.mu.Lock()
		session.AssistantRun = nil
		sess := session.ShellSession
		stdin := session.ShellStdin
		hasTermCmd := session.TerminalCommand != nil
		session.mu.Unlock()

		if echoed {
			if sess != nil && stdin != nil && !hasTermCmd {
				_, _ = stdin.Write([]byte("\r"))
			} else {
				m.terminalOutput(session, "\r\n")
			}
		}
	}()

	if !confirmed && (risk || approvalMode == "request") {
		token := uuid.NewString()
		approval := &assistantApprovalState{
			token: token,
			ch:    make(chan bool, 1),
		}
		run.mu.Lock()
		run.approval = approval
		run.mu.Unlock()

		reason := "请确认是否执行此命令。"
		if risk {
			reason = "此命令涉及删除操作，请核对目标路径后确认。"
		}
		m.emit(session.ID, "assistant-approval", map[string]any{
			"token":   token,
			"command": command,
			"reason":  reason,
		})

		timer := time.NewTimer(5 * time.Minute)
		var accepted bool
		select {
		case accepted = <-approval.ch:
			timer.Stop()
		case <-timer.C:
			approval.finish(false)
			accepted = false
		}

		run.mu.Lock()
		run.approval = nil
		run.mu.Unlock()

		if !accepted {
			return AssistantCommandResult{Canceled: true}, nil
		}
	}

	run.mu.Lock()
	stopped := run.stopped
	run.mu.Unlock()
	if stopped {
		return AssistantCommandResult{Canceled: true}, nil
	}

	echoed = true
	m.terminalOutput(session, "\r\n$ "+command+"\r\n")

	execCmd := "cd " + shellQuote(shellCwd) + " && { " + command + "\n}"
	res, err := m.Exec(session, execCmd, execOptions{
		Structured: true,
		OnSession: func(sshSess *ssh.Session) {
			run.mu.Lock()
			run.sess = sshSess
			alreadyStopped := run.stopped
			run.mu.Unlock()
			if alreadyStopped {
				_ = sshSess.Signal(ssh.SIGINT)
				_ = sshSess.Close()
			}
		},
		OnOutput: func(text string) {
			normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
			m.terminalOutput(session, normalized)
			m.emit(session.ID, "assistant-output", text)
		},
	})
	if err != nil {
		return AssistantCommandResult{}, err
	}

	run.mu.Lock()
	stopped = run.stopped
	run.mu.Unlock()

	return AssistantCommandResult{
		Output:   res.Output,
		ExitCode: res.ExitCode,
		Signal:   res.Signal,
		Stopped:  stopped,
		Duration: time.Since(started).Milliseconds(),
	}, nil
}

func (m *SSHManager) ApproveAssistantCommand(id, token string, accepted bool) (bool, error) {
	session, err := m.Get(id)
	if err != nil {
		return false, err
	}
	session.mu.Lock()
	run := session.AssistantRun
	session.mu.Unlock()
	if run == nil {
		return false, errors.New("此执行确认已失效")
	}
	run.mu.Lock()
	approval := run.approval
	run.mu.Unlock()
	if approval == nil || approval.token != token {
		return false, errors.New("此执行确认已失效")
	}
	approval.finish(accepted)
	return true, nil
}

func (m *SSHManager) StopAssistantCommand(id string) (bool, error) {
	session, err := m.Get(id)
	if err != nil {
		return false, err
	}
	session.mu.Lock()
	run := session.AssistantRun
	session.mu.Unlock()
	if run == nil {
		return false, nil
	}
	run.mu.Lock()
	run.stopped = true
	approval := run.approval
	sshSess := run.sess
	run.mu.Unlock()

	if approval != nil {
		approval.finish(false)
	}
	if sshSess != nil {
		_ = sshSess.Signal(ssh.SIGINT)
		_ = sshSess.Close()
	}
	return true, nil
}

func SendDesktopNotification(title, body string) {
	if runtime.GOOS != "darwin" {
		return
	}
	safeTitle := truncateRunes(title, 100)
	safeBody := truncateRunes(body, 240)
	script := "on run argv\ndisplay notification (item 1 of argv) with title (item 2 of argv)\nend run"
	_ = exec.Command("osascript", "-e", script, safeBody, safeTitle).Start()
}
