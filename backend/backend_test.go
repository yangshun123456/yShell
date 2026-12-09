package backend

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"
)

func TestSecretBoxSealOpenAndErrors(t *testing.T) {
	box := NewMemorySecretBox()
	cipher, err := box.Seal("s3cr3t-密码!")
	if err != nil {
		t.Fatalf("Seal failed: %v", err)
	}
	if !strings.HasPrefix(cipher, "v1:") {
		t.Fatalf("expected v1: prefix, got %q", cipher)
	}
	plain, err := box.Open(cipher, "fallback")
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	if plain != "s3cr3t-密码!" {
		t.Fatalf("unexpected plaintext %q", plain)
	}

	// Tampered ciphertext returns recovery message.
	tampered := cipher[:len(cipher)-2] + "AA"
	if _, err := box.Open(tampered, "请重新填写密码"); err == nil || err.Error() != "请重新填写密码" {
		t.Fatalf("expected recovery message on tampered ciphertext, got %v", err)
	}

	// Legacy Electron ciphertext without v1: prefix returns recovery message.
	if _, err := box.Open("legacyBase64Cipher==", "密文不兼容请重填"); err == nil || err.Error() != "密文不兼容请重填" {
		t.Fatalf("expected recovery message on legacy ciphertext, got %v", err)
	}
}

func TestStoreRoundtripBrokenBackupAndExport(t *testing.T) {
	tmpDir := t.TempDir()
	store := NewStore(tmpDir)
	box := NewMemorySecretBox()

	enc, err := box.Seal("pw-123")
	if err != nil {
		t.Fatal(err)
	}
	store.State.Servers = []ServerRecord{
		{ID: "s1", Name: "prod", Host: "10.0.0.1", Port: 22, User: "root", Secret: enc},
	}
	if err := store.Save(); err != nil {
		t.Fatalf("Save failed: %v", err)
	}

	reloaded := NewStore(tmpDir)
	if err := reloaded.Load(); err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if len(reloaded.State.Servers) != 1 || reloaded.State.Servers[0].Name != "prod" {
		t.Fatalf("unexpected servers after reload: %+v", reloaded.State.Servers)
	}

	payload, err := BuildServerExportPayload(reloaded.State.Servers, box.Open)
	if err != nil {
		t.Fatalf("BuildServerExportPayload failed: %v", err)
	}
	if payload.Version != 1 || len(payload.Servers) != 1 || payload.Servers[0].Password != "pw-123" {
		t.Fatalf("unexpected export payload: %+v", payload)
	}

	// Corrupted workspace.json should be backed up to .broken-* and reset cleanly.
	if err := os.WriteFile(filepath.Join(tmpDir, "workspace.json"), []byte("{not-json"), 0o600); err != nil {
		t.Fatal(err)
	}
	brokenStore := NewStore(tmpDir)
	if err := brokenStore.Load(); err != nil {
		t.Fatalf("Load corrupted failed: %v", err)
	}
	if len(brokenStore.State.Servers) != 0 {
		t.Fatalf("expected empty servers after corrupted reset")
	}
	matches, _ := filepath.Glob(filepath.Join(tmpDir, "workspace.json.broken-*"))
	if len(matches) != 1 {
		t.Fatalf("expected 1 broken backup file, got %d", len(matches))
	}
}

func TestSecurityGuardsAndAbsolutePaths(t *testing.T) {
	if !HasRelativeDeleteGlob("rm -rf ./*") {
		t.Fatalf("expected rm -rf ./* to be flagged")
	}
	if !HasRelativeDeleteGlob("cd /tmp && rm -rf *.log") {
		t.Fatalf("expected relative glob to be flagged")
	}
	if HasRelativeDeleteGlob("rm -rf /tmp/logs/*.log") {
		t.Fatalf("absolute glob should be allowed")
	}

	if !IsRiskyCommand("sudo rm -rf /var/tmp/x") {
		t.Fatalf("expected sudo rm -rf to be risky")
	}
	if !IsRiskyCommand("docker system prune -af") {
		t.Fatalf("expected docker prune to be risky")
	}
	if IsRiskyCommand("ls -la /var/log") {
		t.Fatalf("ls should not be risky")
	}

	if p, err := absoluteRemotePath("/var/log/../log/app.log"); err != nil || p != "/var/log/app.log" {
		t.Fatalf("unexpected normalized path: %q, err=%v", p, err)
	}
	if _, err := absoluteRemotePath("relative/path"); err == nil {
		t.Fatalf("expected error for relative path")
	}
	if _, err := absoluteRemotePath("/bad\x00path"); err == nil {
		t.Fatalf("expected error for null byte path")
	}
}

func TestWorkflowMigrationValidationTemplatesAndExecution(t *testing.T) {
	legacyJSON := json.RawMessage(`{
		"id": "tpl-1",
		"name": "部署模板",
		"steps": [
			{"op": "upload", "source": "{{本地包}}", "dest": "{{目标目录}}/{{本地包:文件名}}"},
			{"op": "command", "command": "echo ok"}
		]
	}`)
	wf, ok := MigrateLegacyTemplateJSON(legacyJSON)
	if !ok {
		t.Fatalf("MigrateLegacyTemplateJSON failed")
	}
	if wf.Version != 2 || len(wf.Nodes) != 4 || len(wf.Edges) != 3 {
		t.Fatalf("unexpected migrated workflow: %+v", wf)
	}
	if !WorkflowNeedsSsh(wf) {
		t.Fatalf("expected migrated workflow to require SSH")
	}
	if err := ValidateWorkflow(wf, nil); err != nil {
		t.Fatalf("ValidateWorkflow failed on valid graph: %v", err)
	}

	// Missing start node.
	noStart := Workflow{
		Name:  "bad",
		Nodes: []WorkflowNode{{ID: "n1", Type: "template", Data: map[string]any{"content": "hi"}}},
	}
	if err := ValidateWorkflow(noStart, nil); err == nil {
		t.Fatalf("expected error when start node missing")
	}

	// Duplicate outbound handle.
	dupHandle := Workflow{
		Name: "dup",
		Nodes: []WorkflowNode{
			{ID: "start", Type: "start", Data: map[string]any{}},
			{ID: "a", Type: "template", Data: map[string]any{}},
			{ID: "b", Type: "template", Data: map[string]any{}},
		},
		Edges: []WorkflowEdge{
			{ID: "e1", Source: "start", SourceHandle: "default", Target: "a", TargetHandle: "in"},
			{ID: "e2", Source: "start", SourceHandle: "default", Target: "b", TargetHandle: "in"},
		},
	}
	if err := ValidateWorkflow(dupHandle, nil); err == nil {
		t.Fatalf("expected duplicate handle error")
	}

	// Cycle detection.
	cyclic := Workflow{
		Name: "cycle",
		Nodes: []WorkflowNode{
			{ID: "start", Type: "start", Data: map[string]any{}},
			{ID: "a", Type: "template", Data: map[string]any{}},
			{ID: "b", Type: "template", Data: map[string]any{}},
		},
		Edges: []WorkflowEdge{
			{ID: "e1", Source: "start", SourceHandle: "default", Target: "a", TargetHandle: "in"},
			{ID: "e2", Source: "a", SourceHandle: "default", Target: "b", TargetHandle: "in"},
			{ID: "e3", Source: "b", SourceHandle: "default", Target: "a", TargetHandle: "in"},
		},
	}
	if err := ValidateWorkflow(cyclic, nil); err == nil {
		t.Fatalf("expected cycle error")
	}

	// Template resolution & IfElse evaluation.
	ctxMap := map[string]any{
		"start": map[string]any{"pkg": "/Users/test/release.tar.gz", "count": 5},
		"tpl1":  map[string]any{"text": "hello"},
	}
	if got := ResolveTemplate("file={{pkg:文件名}} msg={{#tpl1.text#}}", ctxMap); got != "file=release.tar.gz msg=hello" {
		t.Fatalf("unexpected template result: %q", got)
	}
	if got := ResolveSingleRef("{{#start.count#}}", ctxMap); got != 5 {
		t.Fatalf("unexpected single ref result: %#v", got)
	}

	ifNode := WorkflowNode{
		ID:   "if1",
		Type: "if_else",
		Data: map[string]any{
			"branches": []map[string]any{
				{
					"id":    "gt3",
					"label": "大于3",
					"logic": "and",
					"conditions": []map[string]any{
						{"variable": "{{#start.count#}}", "operator": "gt", "value": "3"},
					},
				},
			},
		},
	}
	handle, _, err := EvaluateIfElse(ifNode, ctxMap)
	if err != nil || handle != "gt3" {
		t.Fatalf("expected branch gt3, got %q (err=%v)", handle, err)
	}

	// End-to-end execution: start -> template -> if_else -> approval -> end.
	engine := NewWorkflowEngine(WorkflowDeps{})
	e2eWf := Workflow{
		ID:   "wf-e2e",
		Name: "端到端无SSH流程",
		Nodes: []WorkflowNode{
			{
				ID:   "start",
				Type: "start",
				Data: map[string]any{
					"variables": []map[string]any{
						{"key": "env", "label": "环境", "type": "text", "required": true},
					},
				},
			},
			{
				ID:   "tpl",
				Type: "template",
				Data: map[string]any{"title": "拼装消息", "content": "deploy:{{#start.env#}}"},
			},
			{
				ID:   "cond",
				Type: "if_else",
				Data: map[string]any{
					"branches": []map[string]any{
						{
							"id":    "prod",
							"label": "生产分支",
							"logic": "and",
							"conditions": []map[string]any{
								{"variable": "{{#tpl.text#}}", "operator": "contains", "value": "production"},
							},
						},
					},
				},
			},
			{
				ID:   "appr",
				Type: "approval",
				Data: map[string]any{"title": "发布确认", "message": "确认发布？"},
			},
			{
				ID:   "end",
				Type: "end",
				Data: map[string]any{
					"outputs": []map[string]any{
						{"key": "summary", "label": "摘要", "valueTemplate": "{{#tpl.text#}}"},
					},
				},
			},
		},
		Edges: []WorkflowEdge{
			{ID: "e1", Source: "start", SourceHandle: "default", Target: "tpl", TargetHandle: "in"},
			{ID: "e2", Source: "tpl", SourceHandle: "default", Target: "cond", TargetHandle: "in"},
			{ID: "e3", Source: "cond", SourceHandle: "prod", Target: "appr", TargetHandle: "in"},
			{ID: "e4", Source: "appr", SourceHandle: "default", Target: "end", TargetHandle: "in"},
		},
	}

	record, err := engine.RunWorkflow(WorkflowExecuteOptions{
		RunID:    "run-e2e-1",
		Workflow: e2eWf,
		Inputs:   map[string]any{"env": "production"},
		Emit: func(ev map[string]any) {
			if ev["kind"] == "node-approval" {
				go func() {
					_, _ = engine.ApproveWorkflow(asString(ev["runId"]), asString(ev["token"]), true)
				}()
			}
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflow failed: %v", err)
	}
	if record.Status != "completed" {
		t.Fatalf("expected completed status, got %q (err=%q)", record.Status, record.Error)
	}
	if record.FinalOutputs["summary"] != "deploy:production" {
		t.Fatalf("unexpected final output: %+v", record.FinalOutputs)
	}

	// StopWorkflow cancels active delay node promptly.
	delayWf := Workflow{
		ID:   "wf-delay",
		Name: "延时取消测试",
		Nodes: []WorkflowNode{
			{ID: "start", Type: "start", Data: map[string]any{}},
			{ID: "d1", Type: "delay", Data: map[string]any{"seconds": 60}},
			{ID: "end", Type: "end", Data: map[string]any{}},
		},
		Edges: []WorkflowEdge{
			{ID: "e1", Source: "start", SourceHandle: "default", Target: "d1", TargetHandle: "in"},
			{ID: "e2", Source: "d1", SourceHandle: "default", Target: "end", TargetHandle: "in"},
		},
	}
	startedAt := time.Now()
	rec, err := engine.RunWorkflow(WorkflowExecuteOptions{
		RunID:    "run-cancel-1",
		Workflow: delayWf,
		Emit: func(ev map[string]any) {
			if ev["kind"] == "node-start" && ev["nodeId"] == "d1" {
				go func() {
					time.Sleep(30 * time.Millisecond)
					engine.StopWorkflow("run-cancel-1")
				}()
			}
		},
	})
	if err != nil {
		t.Fatalf("RunWorkflow cancel failed: %v", err)
	}
	if rec.Status != "canceled" {
		t.Fatalf("expected canceled status, got %q", rec.Status)
	}
	if time.Since(startedAt) > 2*time.Second {
		t.Fatalf("StopWorkflow took too long to cancel delay")
	}
}

func TestActivationDisabledByDefault(t *testing.T) {
	t.Setenv("YOYONG_SKIP_ACTIVATION", "")
	store := NewStore(t.TempDir())
	box := NewMemorySecretBox()
	svc := NewActivationService(store, box)
	if !svc.Status() {
		t.Fatalf("expected activation status to be true by default")
	}
	if err := svc.Activate(""); err != nil {
		t.Fatalf("expected Activate to succeed as no-op, got %v", err)
	}
}

func TestMigrateLegacyStorePriority(t *testing.T) {
	root := t.TempDir()
	firstLegacy := filepath.Join(root, "有用小铺 · 服务器工作台")
	secondLegacy := filepath.Join(root, "有用小铺 SSH")
	if err := os.MkdirAll(firstLegacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(secondLegacy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(firstLegacy, "workspace.json"), []byte(`{"servers":[{"id":"from-first","name":"srv1","host":"1.2.3.4","port":22,"user":"root"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(secondLegacy, "workspace.json"), []byte(`{"servers":[{"id":"from-second","name":"srv2","host":"5.6.7.8","port":22,"user":"root"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}

	// 1. 两个旧目录同时存在时优先迁移第一个目录的 workspace.json
	targetDir := filepath.Join(root, "yoyong-ssh")
	store := NewStore(targetDir)
	store.migrateLegacyFromDirs([]string{firstLegacy, secondLegacy})
	got, err := os.ReadFile(filepath.Join(targetDir, "workspace.json"))
	if err != nil {
		t.Fatalf("expected migrated workspace.json, got err: %v", err)
	}
	if !strings.Contains(string(got), "from-first") {
		t.Fatalf("expected content from first legacy dir, got %s", string(got))
	}

	// 2. 目标目录已有 workspace.json 时不会被覆盖
	existingPayload := `{"servers":[{"id":"existing","name":"keep","host":"9.9.9.9","port":22,"user":"root"}]}`
	if err := os.WriteFile(filepath.Join(targetDir, "workspace.json"), []byte(existingPayload), 0o600); err != nil {
		t.Fatal(err)
	}
	store.migrateLegacyFromDirs([]string{firstLegacy, secondLegacy})
	after, err := os.ReadFile(filepath.Join(targetDir, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != existingPayload {
		t.Fatalf("expected existing workspace.json not to be overwritten, got %s", string(after))
	}
}

func TestPreferredHostKeyAlgorithmsOrderAndNegotiation(t *testing.T) {
	if len(preferredHostKeyAlgorithms) == 0 || preferredHostKeyAlgorithms[0] != ssh.KeyAlgoED25519 {
		t.Fatalf("expected first preferred host key algo to be %s, got %v", ssh.KeyAlgoED25519, preferredHostKeyAlgorithms)
	}

	// 验证关键算法顺序与 ssh2 一致且无重复项
	seen := make(map[string]int, len(preferredHostKeyAlgorithms))
	for i, algo := range preferredHostKeyAlgorithms {
		if prev, dup := seen[algo]; dup {
			t.Fatalf("duplicate host key algorithm %q at indices %d and %d", algo, prev, i)
		}
		seen[algo] = i
	}
	expectedOrder := []string{
		ssh.KeyAlgoED25519,
		ssh.KeyAlgoECDSA256,
		ssh.KeyAlgoRSASHA512,
		ssh.KeyAlgoRSASHA256,
	}
	for i := 0; i < len(expectedOrder)-1; i++ {
		a, okA := seen[expectedOrder[i]]
		b, okB := seen[expectedOrder[i+1]]
		if !okA || !okB || a >= b {
			t.Fatalf("expected %s before %s in preferredHostKeyAlgorithms, got %v", expectedOrder[i], expectedOrder[i+1], preferredHostKeyAlgorithms)
		}
	}

	// 启动同时携带 RSA-2048 与 Ed25519 主机密钥的回环 SSH 服务端，验证优先协商出 Ed25519
	rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key failed: %v", err)
	}
	rsaSigner, err := ssh.NewSignerFromKey(rsaKey)
	if err != nil {
		t.Fatalf("rsa signer failed: %v", err)
	}
	_, edPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key failed: %v", err)
	}
	edSigner, err := ssh.NewSignerFromKey(edPriv)
	if err != nil {
		t.Fatalf("ed25519 signer failed: %v", err)
	}

	srvCfg := &ssh.ServerConfig{NoClientAuth: true}
	// 先注册 RSA 再注册 Ed25519，确保协商结果由客户端偏好决定
	srvCfg.AddHostKey(rsaSigner)
	srvCfg.AddHostKey(edSigner)

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen failed: %v", err)
	}
	defer ln.Close()

	srvDone := make(chan error, 1)
	go func() {
		conn, acceptErr := ln.Accept()
		if acceptErr != nil {
			srvDone <- acceptErr
			return
		}
		defer conn.Close()
		sConn, chans, reqs, hsErr := ssh.NewServerConn(conn, srvCfg)
		if hsErr != nil {
			srvDone <- hsErr
			return
		}
		go ssh.DiscardRequests(reqs)
		go func() {
			for ch := range chans {
				_ = ch.Reject(ssh.UnknownChannelType, "unused")
			}
		}()
		srvDone <- nil
		_ = sConn.Wait()
	}()

	var negotiatedType, negotiatedFingerprint string
	edSum := sha256.Sum256(edSigner.PublicKey().Marshal())
	expectedEdFingerprint := hex.EncodeToString(edSum[:])

	clientCfg := &ssh.ClientConfig{
		User:              "test",
		HostKeyAlgorithms: preferredHostKeyAlgorithms,
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			negotiatedType = key.Type()
			sum := sha256.Sum256(key.Marshal())
			negotiatedFingerprint = hex.EncodeToString(sum[:])
			return nil
		},
		Timeout: 5 * time.Second,
	}

	cConn, err := net.DialTimeout("tcp", ln.Addr().String(), 5*time.Second)
	if err != nil {
		t.Fatalf("dial failed: %v", err)
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(cConn, ln.Addr().String(), clientCfg)
	if err != nil {
		_ = cConn.Close()
		t.Fatalf("client handshake failed: %v", err)
	}
	go ssh.DiscardRequests(reqs)
	go func() {
		for ch := range chans {
			_ = ch.Reject(ssh.UnknownChannelType, "unused")
		}
	}()
	_ = sshConn.Close()

	if hsErr := <-srvDone; hsErr != nil {
		t.Fatalf("server handshake error: %v", hsErr)
	}
	if negotiatedType != ssh.KeyAlgoED25519 {
		t.Fatalf("expected negotiated host key type %s, got %s", ssh.KeyAlgoED25519, negotiatedType)
	}
	if negotiatedFingerprint != expectedEdFingerprint {
		t.Fatalf("expected Ed25519 fingerprint %s, got %s", expectedEdFingerprint, negotiatedFingerprint)
	}
}

func TestAppBoundMethodsHaveNoRawAnyInputsAndAcceptNullJSON(t *testing.T) {
	appType := reflect.TypeOf(&App{})
	for i := 0; i < appType.NumMethod(); i++ {
		m := appType.Method(i)
		// Method.Type index 0 is receiver (*App)
		for p := 1; p < m.Type.NumIn(); p++ {
			paramType := m.Type.In(p)
			if paramType.Kind() == reflect.Interface && paramType.NumMethod() == 0 {
				t.Fatalf("exported method App.%s parameter #%d uses raw any/interface{}, which panics in Wails v2 when frontend passes null", m.Name, p)
			}
		}
	}

	tmp := t.TempDir()
	store := NewStore(tmp)
	box := NewMemorySecretBox()
	app := NewApp()
	app.store = store
	app.box = box
	app.activation = NewActivationService(store, box)
	app.sshMgr = NewSSHManager(nil, nil)
	app.sftpMgr = NewSFTPManager(app.sshMgr, nil, nil, nil)
	app.modelSvc = NewModelService(store, box)

	appVal := reflect.ValueOf(app)
	simulateWailsCall := func(methodName string, rawArgs []string) {
		t.Helper()
		method := appVal.MethodByName(methodName)
		if !method.IsValid() {
			t.Fatalf("missing method App.%s", methodName)
		}
		mType := method.Type()
		if len(rawArgs) != mType.NumIn() {
			t.Fatalf("App.%s arg mismatch: got %d want %d", methodName, len(rawArgs), mType.NumIn())
		}
		callArgs := make([]reflect.Value, len(rawArgs))
		for i, raw := range rawArgs {
			inType := mType.In(i)
			holder := reflect.New(inType).Interface()
			if err := json.Unmarshal([]byte(raw), holder); err != nil {
				t.Fatalf("App.%s arg %d unmarshal failed: %v", methodName, i, err)
			}
			callArgs[i] = reflect.ValueOf(holder).Elem()
		}
		// Must not panic (would return business error for missing session/model)
		_ = method.Call(callArgs)
	}

	simulateWailsCall("File", []string{`"sess-missing"`, `"readText"`, `"/temp.txt"`, `null`})
	simulateWailsCall("File", []string{`"sess-missing"`, `"rename"`, `"/a"`, `"/b"`})
	simulateWailsCall("File", []string{`"sess-missing"`, `"saveText"`, `"/a"`, `{"text":"hi","version":"v1"}`})
	simulateWailsCall("Plan", []string{`null`})
	simulateWailsCall("Plan", []string{`{"request":"hello"}`})
}
