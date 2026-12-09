package backend

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

type terminalCommandState struct {
	id     string
	output strings.Builder
	done   chan struct{}
	once   sync.Once
	status int
	err    error
}

func (t *terminalCommandState) finish(status int, err error) {
	t.once.Do(func() {
		t.status = status
		t.err = err
		close(t.done)
	})
}

func (t *terminalCommandState) appendOutput(text string) {
	t.output.WriteString(text)
	if t.output.Len() > 65536 {
		s := t.output.String()
		t.output.Reset()
		t.output.WriteString(tailBytesUTF8(s, 65536))
	}
}

type assistantApprovalState struct {
	token string
	ch    chan bool
	once  sync.Once
}

func (a *assistantApprovalState) finish(accepted bool) {
	a.once.Do(func() {
		a.ch <- accepted
		close(a.ch)
	})
}

type assistantRunState struct {
	mu       sync.Mutex
	sess     *ssh.Session
	stopped  bool
	approval *assistantApprovalState
}

type SSHSession struct {
	ID              string
	Server          PublicServer
	Client          *ssh.Client
	SFTP            *sftp.Client
	ShellSession    *ssh.Session
	ShellStdin      io.WriteCloser
	ShellCwd        string
	Cwd             string
	Buffer          string
	Sequence        int64
	TerminalMarker  string
	TerminalCommand *terminalCommandState
	AssistantRun    *assistantRunState
	Closed          bool

	mu            sync.Mutex
	keepaliveStop chan struct{}
	closeOnce     sync.Once
}

type testedHostRecord struct {
	host        string
	port        int
	fingerprint string
}

type SSHManager struct {
	mu          sync.RWMutex
	sessions    map[string]*SSHSession
	testedHosts map[string]testedHostRecord
	emitFn      func(SSHEvent)
	confirmFn   func(title, detail, confirmLabel string) bool
	onSessClose func(sessionID string)
}

func NewSSHManager(emitFn func(SSHEvent), confirmFn func(title, detail, confirmLabel string) bool) *SSHManager {
	return &SSHManager{
		sessions:    make(map[string]*SSHSession),
		testedHosts: make(map[string]testedHostRecord),
		emitFn:      emitFn,
		confirmFn:   confirmFn,
	}
}

func (m *SSHManager) emit(sessionID, kind string, data any) {
	if m.emitFn != nil {
		m.emitFn(SSHEvent{ID: sessionID, Kind: kind, Data: data})
	}
}

func (m *SSHManager) Get(id string) (*SSHSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	s := m.sessions[id]
	if s == nil {
		return nil, errors.New("SSH 会话不可用")
	}
	return s, nil
}

func (m *SSHManager) CloseSession(s *SSHSession) {
	if s == nil {
		return
	}
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.Closed = true
		if s.keepaliveStop != nil {
			close(s.keepaliveStop)
		}
		if s.AssistantRun != nil && s.AssistantRun.approval != nil {
			s.AssistantRun.approval.finish(false)
		}
		if s.TerminalCommand != nil {
			s.TerminalCommand.finish(0, errors.New("终端已断开"))
		}
		s.mu.Unlock()

		m.mu.Lock()
		delete(m.sessions, s.ID)
		m.mu.Unlock()

		if m.onSessClose != nil {
			m.onSessClose(s.ID)
		}
		if s.ShellSession != nil {
			_ = s.ShellSession.Close()
		}
		if s.SFTP != nil {
			_ = s.SFTP.Close()
		}
		if s.Client != nil {
			_ = s.Client.Close()
		}
	})
}

func (m *SSHManager) CloseAll() {
	m.mu.RLock()
	list := make([]*SSHSession, 0, len(m.sessions))
	for _, s := range list {
		_ = s
	}
	for _, s := range m.sessions {
		list = append(list, s)
	}
	m.mu.RUnlock()
	for _, s := range list {
		m.CloseSession(s)
	}
}

func shellQuote(str string) string {
	return "'" + strings.ReplaceAll(str, "'", "'\\''") + "'"
}

func absoluteRemotePath(value string) (string, error) {
	if !strings.HasPrefix(value, "/") || strings.ContainsRune(value, 0) {
		return "", errors.New("请输入远程绝对路径")
	}
	cleaned := path.Clean(value)
	if !strings.HasPrefix(cleaned, "/") {
		return "/", nil
	}
	return cleaned, nil
}

func tailBytesUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	start := len(s) - maxBytes
	for start < len(s) && !utf8.RuneStart(s[start]) {
		start++
	}
	return s[start:]
}

type utf8StreamDecoder struct {
	buf []byte
}

func (d *utf8StreamDecoder) Write(chunk []byte) string {
	if len(chunk) == 0 {
		return ""
	}
	d.buf = append(d.buf, chunk...)
	if utf8.Valid(d.buf) {
		out := string(d.buf)
		d.buf = d.buf[:0]
		return out
	}
	// Hold back up to 3 trailing incomplete UTF-8 bytes.
	cut := len(d.buf)
	for back := 1; back <= 3 && back <= len(d.buf); back++ {
		if utf8.RuneStart(d.buf[len(d.buf)-back]) {
			if !utf8.FullRune(d.buf[len(d.buf)-back:]) {
				cut = len(d.buf) - back
			}
			break
		}
	}
	out := string(d.buf[:cut])
	d.buf = append([]byte(nil), d.buf[cut:]...)
	return out
}

func (d *utf8StreamDecoder) Flush() string {
	if len(d.buf) == 0 {
		return ""
	}
	out := string(d.buf)
	d.buf = nil
	return out
}

// preferredHostKeyAlgorithms aligns host-key negotiation priority with ssh2 / OpenSSH
// so Ed25519 fingerprints migrated from Electron match without false mismatch warnings.
var preferredHostKeyAlgorithms = []string{
	ssh.KeyAlgoED25519,
	ssh.KeyAlgoECDSA256,
	ssh.KeyAlgoECDSA384,
	ssh.KeyAlgoECDSA521,
	ssh.KeyAlgoRSASHA512,
	ssh.KeyAlgoRSASHA256,
	ssh.KeyAlgoRSA,
	ssh.CertAlgoED25519v01,
	ssh.CertAlgoECDSA256v01,
	ssh.CertAlgoECDSA384v01,
	ssh.CertAlgoECDSA521v01,
	ssh.CertAlgoRSASHA512v01,
	ssh.CertAlgoRSASHA256v01,
}

func (m *SSHManager) authenticate(server *ServerRecord, box *SecretBox, passwordOverride *string) (*ssh.Client, error) {
	var password string
	if passwordOverride != nil {
		password = *passwordOverride
	} else if server.Secret != "" {
		msg := "无法读取已保存的 SSH 密码，请编辑服务器并重新填写密码后保存。"
		if server.KeyPath != "" {
			msg = "无法读取已保存的私钥口令，请编辑服务器并重新填写口令后保存。"
		}
		plain, err := box.Open(server.Secret, msg)
		if err != nil {
			return nil, err
		}
		password = plain
	}

	var authMethods []ssh.AuthMethod
	if server.KeyPath != "" {
		keyBytes, err := os.ReadFile(server.KeyPath)
		if err != nil {
			return nil, fmt.Errorf("无法读取私钥文件 %s: %w", server.KeyPath, err)
		}
		var signer ssh.Signer
		if password != "" {
			signer, err = ssh.ParsePrivateKeyWithPassphrase(keyBytes, []byte(password))
		} else {
			signer, err = ssh.ParsePrivateKey(keyBytes)
		}
		if err != nil {
			return nil, fmt.Errorf("私钥解析失败: %w", err)
		}
		authMethods = append(authMethods, ssh.PublicKeys(signer))
	} else {
		if password != "" {
			authMethods = append(authMethods, ssh.Password(password))
			authMethods = append(authMethods, ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
				if len(questions) == 1 && !echos[0] && (strings.Contains(strings.ToLower(questions[0]), "password") || strings.Contains(questions[0], "密码")) {
					return []string{password}, nil
				}
				return make([]string, len(questions)), nil
			}))
		}
	}

	var rejectedErr error
	hostKeyCallback := func(hostname string, remote net.Addr, key ssh.PublicKey) error {
		sum := sha256.Sum256(key.Marshal())
		hexHash := hex.EncodeToString(sum[:])
		if server.Fingerprint == hexHash {
			return nil
		}
		if server.Fingerprint != "" {
			rejectedErr = errors.New("服务器指纹已变化。请核验服务器后重新创建连接配置。")
			return rejectedErr
		}
		fp := strings.TrimRight(base64.StdEncoding.EncodeToString(sum[:]), "=")
		detail := server.Host + "\nSHA256:" + fp
		accepted := false
		if m.confirmFn != nil {
			accepted = m.confirmFn("确认服务器指纹", detail, "信任并连接")
		}
		if !accepted {
			rejectedErr = errors.New("已取消服务器指纹确认")
			return rejectedErr
		}
		server.Fingerprint = hexHash
		return nil
	}

	config := &ssh.ClientConfig{
		User:              server.User,
		Auth:              authMethods,
		HostKeyCallback:   hostKeyCallback,
		HostKeyAlgorithms: preferredHostKeyAlgorithms,
		Timeout:           15 * time.Second,
	}
	addr := net.JoinHostPort(server.Host, fmt.Sprintf("%d", server.Port))
	conn, err := net.DialTimeout("tcp", addr, 15*time.Second)
	if err != nil {
		return nil, fmt.Errorf("SSH 连接失败: %w", err)
	}
	c, chans, reqs, err := ssh.NewClientConn(conn, addr, config)
	if err != nil {
		_ = conn.Close()
		if rejectedErr != nil {
			return nil, rejectedErr
		}
		return nil, err
	}
	return ssh.NewClient(c, chans, reqs), nil
}

func (m *SSHManager) TestServer(store *Store, box *SecretBox, draft ServerDraft) error {
	host := strings.TrimSpace(draft.Host)
	user := strings.TrimSpace(draft.User)
	port := int(draft.Port)
	if host == "" || user == "" || port < 1 || port > 65535 {
		return errors.New("请填写主机、用户名和有效端口")
	}

	store.mu.RLock()
	var old *ServerRecord
	for i := range store.State.Servers {
		if store.State.Servers[i].ID == draft.ID {
			copySrv := store.State.Servers[i]
			old = &copySrv
			break
		}
	}
	store.mu.RUnlock()

	srv := ServerRecord{
		Host:    host,
		Port:    port,
		User:    user,
		KeyPath: draft.KeyPath,
	}
	var passwordPtr *string
	if draft.Password != "" {
		pw := draft.Password
		passwordPtr = &pw
	}
	if old != nil && old.Host == host && old.Port == port {
		srv.Fingerprint = old.Fingerprint
		if !draft.ClearSecret && old.User == user && old.KeyPath == draft.KeyPath {
			srv.Secret = old.Secret
		}
	}

	m.mu.Lock()
	delete(m.testedHosts, "default")
	m.mu.Unlock()

	client, err := m.authenticate(&srv, box, passwordPtr)
	if err != nil {
		return err
	}
	_ = client.Close()

	m.mu.Lock()
	m.testedHosts["default"] = testedHostRecord{
		host:        host,
		port:        port,
		fingerprint: srv.Fingerprint,
	}
	m.mu.Unlock()
	return nil
}

func (m *SSHManager) Connect(store *Store, box *SecretBox, serverID string) (SessionSummary, error) {
	store.mu.RLock()
	var target *ServerRecord
	for i := range store.State.Servers {
		if store.State.Servers[i].ID == serverID {
			copySrv := store.State.Servers[i]
			target = &copySrv
			break
		}
	}
	store.mu.RUnlock()
	if target == nil {
		return SessionSummary{}, errors.New("服务器配置已删除")
	}

	origFingerprint := target.Fingerprint
	client, err := m.authenticate(target, box, nil)
	if err != nil {
		return SessionSummary{}, err
	}

	if target.Fingerprint != origFingerprint {
		store.mu.Lock()
		for i := range store.State.Servers {
			if store.State.Servers[i].ID == serverID {
				store.State.Servers[i].Fingerprint = target.Fingerprint
				break
			}
		}
		store.mu.Unlock()
		_ = store.Save()
	}

	sftpClient, err := sftp.NewClient(client)
	if err != nil {
		_ = client.Close()
		return SessionSummary{}, fmt.Errorf("打开 SFTP 失败: %w", err)
	}
	shellCwd, err := sftpClient.RealPath(".")
	if err != nil || shellCwd == "" {
		shellCwd = "/"
	}

	shellSess, err := client.NewSession()
	if err != nil {
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}
	if err := shellSess.RequestPty("xterm-256color", 24, 80, ssh.TerminalModes{ssh.ECHO: 0}); err != nil {
		_ = shellSess.Close()
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}
	stdin, err := shellSess.StdinPipe()
	if err != nil {
		_ = shellSess.Close()
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}
	stdout, err := shellSess.StdoutPipe()
	if err != nil {
		_ = shellSess.Close()
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}
	stderr, err := shellSess.StderrPipe()
	if err != nil {
		_ = shellSess.Close()
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}
	if err := shellSess.Shell(); err != nil {
		_ = shellSess.Close()
		_ = sftpClient.Close()
		_ = client.Close()
		return SessionSummary{}, err
	}

	s := &SSHSession{
		ID:            uuid.NewString(),
		Server:        ToPublicServer(*target),
		Client:        client,
		SFTP:          sftpClient,
		ShellSession:  shellSess,
		ShellStdin:    stdin,
		ShellCwd:      shellCwd,
		Cwd:           "/",
		keepaliveStop: make(chan struct{}),
	}

	m.mu.Lock()
	m.sessions[s.ID] = s
	m.mu.Unlock()

	m.startKeepalive(s)
	m.followShellDirectory(s, stdout, stderr)

	return SessionSummary{
		ID:     s.ID,
		Server: s.Server,
		Cwd:    s.Cwd,
	}, nil
}

func (m *SSHManager) startKeepalive(s *SSHSession) {
	go func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-s.keepaliveStop:
				return
			case <-ticker.C:
				_, _, err := s.Client.SendRequest("keepalive@openssh.com", true, nil)
				if err != nil {
					m.emit(s.ID, "error", err.Error())
					m.emit(s.ID, "closed", nil)
					m.CloseSession(s)
					return
				}
			}
		}
	}()
}

func (m *SSHManager) terminalOutput(s *SSHSession, text string) {
	if text == "" {
		return
	}
	s.mu.Lock()
	if s.TerminalCommand != nil {
		s.TerminalCommand.appendOutput(text)
	}
	s.Buffer = tailBytesUTF8(s.Buffer+text, 200000)
	s.Sequence++
	seq := s.Sequence
	s.mu.Unlock()
	m.emit(s.ID, "data", map[string]any{"text": text, "sequence": seq})
}

func (m *SSHManager) followShellDirectory(s *SSHSession, stdout, stderr io.Reader) {
	marker := "\x1b]777;" + uuid.NewString() + ";"
	s.TerminalMarker = marker

	go func() {
		dec := &utf8StreamDecoder{}
		buf := make([]byte, 8192)
		for {
			n, err := stderr.Read(buf)
			if n > 0 {
				if text := dec.Write(buf[:n]); text != "" {
					m.terminalOutput(s, text)
				}
			}
			if err != nil {
				if rest := dec.Flush(); rest != "" {
					m.terminalOutput(s, rest)
				}
				return
			}
		}
	}()

	go func() {
		dec := &utf8StreamDecoder{}
		buf := make([]byte, 8192)
		pending := ""
		reported := false
		shellCwd := s.ShellCwd

		for {
			n, err := stdout.Read(buf)
			if n > 0 {
				pending += dec.Write(buf[:n])
				for {
					start := strings.Index(pending, marker)
					if start == -1 {
						break
					}
					if start > 0 {
						m.terminalOutput(s, pending[:start])
					}
					pending = pending[start:]
					endOffset := strings.IndexByte(pending[len(marker):], '\x07')
					if endOffset == -1 {
						if len(pending) <= 8192 {
							goto needMore
						}
						break
					}
					directory := pending[len(marker) : len(marker)+endOffset]
					pending = pending[len(marker)+endOffset+1:]

					s.mu.Lock()
					cmd := s.TerminalCommand
					s.mu.Unlock()
					if cmd != nil && strings.HasPrefix(directory, cmd.id+":") {
						statusStr := directory[len(cmd.id)+1:]
						if isDigits(statusStr) {
							var code int
							_, _ = fmt.Sscanf(statusStr, "%d", &code)
							cmd.finish(code, nil)
						}
						continue
					}
					if !strings.HasPrefix(directory, "/") || hasControlChars(directory) {
						continue
					}
					if reported && directory != shellCwd {
						s.mu.Lock()
						s.Cwd = directory
						s.ShellCwd = directory
						s.mu.Unlock()
						m.emit(s.ID, "cwd", directory)
					} else {
						s.mu.Lock()
						s.ShellCwd = directory
						s.mu.Unlock()
					}
					shellCwd = directory
					reported = true
				}

				tail := len(marker) - 1
				if len(pending) < tail {
					tail = len(pending)
				}
				for tail > 0 && !strings.HasPrefix(marker, pending[len(pending)-tail:]) {
					tail--
				}
				if len(pending) > tail {
					m.terminalOutput(s, pending[:len(pending)-tail])
					pending = pending[len(pending)-tail:]
				}
			}

		needMore:
			if err != nil {
				if rest := dec.Flush(); rest != "" {
					pending += rest
				}
				if pending != "" {
					m.terminalOutput(s, pending)
				}
				_ = s.ShellSession.Wait()
				m.emit(s.ID, "closed", nil)
				m.CloseSession(s)
				return
			}
		}
	}()

	report := "__yoyong_cwd() { printf " + shellQuote("\\033"+marker[1:]+"%s\\007") + " \"$(pwd -P)\"; }"
	bashHook := `case "$(declare -p PROMPT_COMMAND 2>/dev/null)" in "declare -a "*) PROMPT_COMMAND=(__yoyong_cwd "${PROMPT_COMMAND[@]}");; *) PROMPT_COMMAND="__yoyong_cwd${PROMPT_COMMAND:+; $PROMPT_COMMAND}";; esac`
	zshHook := "precmd_functions+=(__yoyong_cwd)"
	initCmd := " " + report + "; if [ -n \"$BASH_VERSION\" ]; then eval " + shellQuote(bashHook) +
		"; elif [ -n \"$ZSH_VERSION\" ]; then eval " + shellQuote(zshHook) + "; fi\rstty echo\r"
	_, _ = s.ShellStdin.Write([]byte(initCmd))
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

type execOptions struct {
	Timeout       time.Duration
	IncludeStderr bool
	Structured    bool
	OnOutput      func(string)
	OnSession     func(*ssh.Session)
}

type execResult struct {
	Output   string
	ExitCode *int
	Signal   string
}

func (m *SSHManager) Exec(s *SSHSession, command string, opts execOptions) (execResult, error) {
	sess, err := s.Client.NewSession()
	if err != nil {
		return execResult{}, err
	}
	defer sess.Close()

	stdoutPipe, err := sess.StdoutPipe()
	if err != nil {
		return execResult{}, err
	}
	stderrPipe, err := sess.StderrPipe()
	if err != nil {
		return execResult{}, err
	}
	if err := sess.Start(command); err != nil {
		return execResult{}, err
	}
	if opts.OnSession != nil {
		opts.OnSession(sess)
	}

	var outMu sync.Mutex
	var stdoutBuf, stderrBuf string

	readPipe := func(r io.Reader, isStderr bool) {
		dec := &utf8StreamDecoder{}
		buf := make([]byte, 8192)
		for {
			n, rerr := r.Read(buf)
			if n > 0 {
				text := dec.Write(buf[:n])
				if text != "" {
					outMu.Lock()
					if isStderr {
						stderrBuf = tailBytesUTF8(stderrBuf+text, 65536)
					} else {
						stdoutBuf = tailBytesUTF8(stdoutBuf+text, 65536)
					}
					outMu.Unlock()
					if opts.OnOutput != nil {
						opts.OnOutput(text)
					}
				}
			}
			if rerr != nil {
				if rest := dec.Flush(); rest != "" {
					outMu.Lock()
					if isStderr {
						stderrBuf = tailBytesUTF8(stderrBuf+rest, 65536)
					} else {
						stdoutBuf = tailBytesUTF8(stdoutBuf+rest, 65536)
					}
					outMu.Unlock()
					if opts.OnOutput != nil {
						opts.OnOutput(rest)
					}
				}
				return
			}
		}
	}

	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); readPipe(stdoutPipe, false) }()
	go func() { defer wg.Done(); readPipe(stderrPipe, true) }()

	waitDone := make(chan error, 1)
	go func() {
		wg.Wait()
		waitDone <- sess.Wait()
	}()

	var waitErr error
	timedOut := false
	if opts.Timeout > 0 {
		timer := time.NewTimer(opts.Timeout)
		select {
		case waitErr = <-waitDone:
			timer.Stop()
		case <-timer.C:
			timedOut = true
			_ = sess.Close()
			<-waitDone
		}
	} else {
		waitErr = <-waitDone
	}

	if timedOut {
		return execResult{}, errors.New("命令等待输出超时")
	}

	var exitCode *int
	var signalName string
	if waitErr == nil {
		zero := 0
		exitCode = &zero
	} else if exitErr, ok := waitErr.(*ssh.ExitError); ok {
		code := exitErr.ExitStatus()
		signalName = exitErr.Signal()
		if signalName == "" {
			exitCode = &code
		}
	} else if !opts.Structured {
		return execResult{}, waitErr
	}

	combined := stdoutBuf
	if stderrBuf != "" {
		if combined != "" {
			combined += "\n" + stderrBuf
		} else {
			combined = stderrBuf
		}
	}

	if opts.Structured {
		return execResult{
			Output:   combined,
			ExitCode: exitCode,
			Signal:   signalName,
		}, nil
	}

	if signalName != "" || (exitCode != nil && *exitCode != 0) {
		msg := stderrBuf
		if msg == "" {
			if signalName != "" {
				msg = "远程命令失败 " + signalName
			} else {
				msg = fmt.Sprintf("远程命令失败 %d", *exitCode)
			}
		}
		return execResult{}, errors.New(msg)
	}

	if opts.IncludeStderr {
		return execResult{Output: combined, ExitCode: exitCode}, nil
	}
	return execResult{Output: stdoutBuf, ExitCode: exitCode}, nil
}

func (m *SSHManager) Write(id, data string) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	if s.ShellStdin == nil {
		return errors.New("终端输入不可用")
	}
	_, err = s.ShellStdin.Write([]byte(data))
	return err
}

func (m *SSHManager) Resize(id string, cols, rows int) error {
	s, err := m.Get(id)
	if err != nil {
		return err
	}
	if s.ShellSession == nil {
		return nil
	}
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return s.ShellSession.WindowChange(rows, cols)
}

func (m *SSHManager) Buffer(id string) (BufferSnapshot, error) {
	s, err := m.Get(id)
	if err != nil {
		return BufferSnapshot{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return BufferSnapshot{Text: s.Buffer, Sequence: s.Sequence}, nil
}

func (m *SSHManager) Attach(id string) (SessionSummary, error) {
	s, err := m.Get(id)
	if err != nil {
		return SessionSummary{}, err
	}
	s.mu.Lock()
	cwd := s.Cwd
	s.mu.Unlock()
	return SessionSummary{ID: s.ID, Server: s.Server, Cwd: cwd}, nil
}
