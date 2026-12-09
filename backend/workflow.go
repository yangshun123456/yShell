package backend

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"golang.org/x/crypto/ssh"
)

const MaxWorkflowSteps = 100

var NodeTypeSet = map[string]bool{
	"start":      true,
	"end":        true,
	"classifier": true,
	"if_else":    true,
	"upload":     true,
	"move":       true,
	"extract":    true,
	"tail":       true,
	"command":    true,
	"llm":        true,
	"delay":      true,
	"approval":   true,
	"template":   true,
	"http":       true,
}

var SSHNodeTypeSet = map[string]bool{
	"upload":  true,
	"move":    true,
	"extract": true,
	"tail":    true,
	"command": true,
}

var ContinueOnErrorTypeSet = map[string]bool{
	"upload":  true,
	"move":    true,
	"extract": true,
	"tail":    true,
	"command": true,
	"llm":     true,
	"http":    true,
}

var DefaultNodeTitles = map[string]string{
	"start":      "开始",
	"end":        "结束",
	"classifier": "意图识别",
	"if_else":    "条件分支",
	"upload":     "上传文件",
	"move":       "移动文件",
	"extract":    "解压归档",
	"tail":       "查看日志",
	"command":    "自定义命令",
	"llm":        "AI 分析",
	"delay":      "延时等待",
	"approval":   "人工确认",
	"template":   "文本模板",
	"http":       "HTTP 请求",
}

var ValidHTTPMethods = map[string]bool{
	"GET": true, "POST": true, "PUT": true, "PATCH": true, "DELETE": true, "HEAD": true,
}

var (
	codeFenceStartRe = regexp.MustCompile("^```(?:json)?\\s*")
	codeFenceEndRe   = regexp.MustCompile("\\s*```$")
	rmSegmentRe      = regexp.MustCompile(`(?:^|[\s;&|()])(?:/[^\s;&|()]+/)?rm[ \t]+([^;|&` + "\n" + `]*)`)
	wordTokenRe      = regexp.MustCompile(`(?:'[^']*'|"[^"]*"|[^\s'"])+`)
	globCharRe       = regexp.MustCompile(`[*?\[]`)
	absWordRe        = regexp.MustCompile(`^['"]?/`)
	modernTokenRe    = regexp.MustCompile(`\{\{#([^#]+?)#\}\}`)
	modernOnlyRe     = regexp.MustCompile(`^\s*\{\{#([^#]+?)#\}\}\s*$`)
	legacyTokenRe    = regexp.MustCompile(`\{\{([^{}#]+?)(?::(文件名|filename))?\}\}`)
	legacyOnlyRe     = regexp.MustCompile(`^\s*\{\{([^{}#]+?)(?::(文件名|filename))?\}\}\s*$`)
	filenameSuffixRe = regexp.MustCompile(`^(.+):(?:文件名|filename)$`)
)

func stripCodeFence(raw string) string {
	s := strings.TrimSpace(raw)
	s = codeFenceStartRe.ReplaceAllString(s, "")
	s = codeFenceEndRe.ReplaceAllString(s, "")
	return strings.TrimSpace(s)
}

func basenameAny(value string) string {
	if value == "" {
		return ""
	}
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return ""
	}
	return parts[len(parts)-1]
}

func HasRelativeDeleteGlob(command string) bool {
	matches := rmSegmentRe.FindAllStringSubmatch(command, -1)
	for _, m := range matches {
		if len(m) < 2 {
			continue
		}
		words := wordTokenRe.FindAllString(m[1], -1)
		for _, w := range words {
			if globCharRe.MatchString(w) && !absWordRe.MatchString(w) {
				return true
			}
		}
	}
	return false
}

func stringifyValue(val any) string {
	if val == nil {
		return ""
	}
	switch v := val.(type) {
	case string:
		return v
	case bool:
		if v {
			return "true"
		}
		return "false"
	case float64:
		if v == float64(int64(v)) {
			return strconv.FormatInt(int64(v), 10)
		}
		return strconv.FormatFloat(v, 'f', -1, 64)
	case int:
		return strconv.Itoa(v)
	case int64:
		return strconv.FormatInt(v, 10)
	case map[string]any, []any:
		b, err := json.Marshal(v)
		if err == nil {
			return string(b)
		}
	}
	b, err := json.Marshal(val)
	if err == nil {
		return string(b)
	}
	return fmt.Sprint(val)
}

func getByPath(contextMap map[string]any, expr string) any {
	trimmed := strings.TrimSpace(expr)
	if trimmed == "" || contextMap == nil {
		return nil
	}
	dotIdx := strings.IndexByte(trimmed, '.')
	if dotIdx == -1 {
		startMap, _ := contextMap["start"].(map[string]any)
		if startMap == nil {
			return nil
		}
		return startMap[trimmed]
	}
	nodeID := strings.TrimSpace(trimmed[:dotIdx])
	field := strings.TrimSpace(trimmed[dotIdx+1:])
	nodeOut, _ := contextMap[nodeID].(map[string]any)
	if nodeOut == nil {
		return nil
	}
	if v, ok := nodeOut[field]; ok {
		return v
	}
	if m := filenameSuffixRe.FindStringSubmatch(field); len(m) == 2 {
		if v, ok := nodeOut[m[1]]; ok {
			return basenameAny(stringifyValue(v))
		}
	}
	var current any = nodeOut
	for _, part := range strings.Split(field, ".") {
		curMap, ok := current.(map[string]any)
		if !ok || curMap == nil {
			return nil
		}
		current = curMap[part]
	}
	return current
}

func ResolveSingleRef(raw any, contextMap map[string]any) any {
	str, ok := raw.(string)
	if !ok {
		return raw
	}
	if m := modernOnlyRe.FindStringSubmatch(str); len(m) == 2 {
		return getByPath(contextMap, m[1])
	}
	if m := legacyOnlyRe.FindStringSubmatch(str); len(m) >= 2 {
		key := strings.TrimSpace(m[1])
		suffix := ""
		if len(m) >= 3 {
			suffix = m[2]
		}
		var val any
		if strings.Contains(key, ".") {
			val = getByPath(contextMap, key)
		} else if startMap, ok := contextMap["start"].(map[string]any); ok && startMap != nil {
			val = startMap[key]
		}
		if suffix != "" {
			return basenameAny(stringifyValue(val))
		}
		return val
	}
	return ResolveTemplate(str, contextMap)
}

func ResolveTemplate(str string, contextMap map[string]any) string {
	if str == "" {
		return ""
	}
	text := modernTokenRe.ReplaceAllStringFunc(str, func(match string) string {
		m := modernTokenRe.FindStringSubmatch(match)
		if len(m) < 2 {
			return ""
		}
		return stringifyValue(getByPath(contextMap, m[1]))
	})
	text = legacyTokenRe.ReplaceAllStringFunc(text, func(match string) string {
		m := legacyTokenRe.FindStringSubmatch(match)
		if len(m) < 2 {
			return ""
		}
		key := strings.TrimSpace(m[1])
		suffix := ""
		if len(m) >= 3 {
			suffix = m[2]
		}
		var val any
		if strings.Contains(key, ".") {
			val = getByPath(contextMap, key)
		} else if startMap, ok := contextMap["start"].(map[string]any); ok && startMap != nil {
			val = startMap[key]
		}
		if suffix != "" {
			return basenameAny(stringifyValue(val))
		}
		return stringifyValue(val)
	})
	return text
}

func asString(v any) string {
	if v == nil {
		return ""
	}
	if s, ok := v.(string); ok {
		return s
	}
	return stringifyValue(v)
}

func asFloat(v any, fallback float64) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	case int64:
		return float64(n)
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(n), 64); err == nil {
			return f
		}
	}
	return fallback
}

func normalizeWorkflowNode(rawNode map[string]any, index int) WorkflowNode {
	nodeType := asString(rawNode["type"])
	id := asString(rawNode["id"])
	if id == "" {
		switch nodeType {
		case "start":
			id = "start"
		case "end":
			id = "end"
		default:
			id = fmt.Sprintf("node_%d", index+1)
		}
	}
	pos := WorkflowPosition{X: float64(index * 320), Y: 180}
	if posMap, ok := rawNode["position"].(map[string]any); ok && posMap != nil {
		pos.X = asFloat(posMap["x"], pos.X)
		pos.Y = asFloat(posMap["y"], pos.Y)
	}
	data := map[string]any{}
	if d, ok := rawNode["data"].(map[string]any); ok && d != nil {
		for k, v := range d {
			data[k] = v
		}
	}
	if strings.TrimSpace(asString(data["title"])) == "" {
		if def, ok := DefaultNodeTitles[nodeType]; ok {
			data["title"] = def
		} else {
			data["title"] = nodeType
		}
	}

	switch nodeType {
	case "start":
		vars := []map[string]any{}
		if rawVars, ok := data["variables"].([]any); ok {
			for _, item := range rawVars {
				vm, ok := item.(map[string]any)
				if !ok || vm == nil {
					continue
				}
				key := strings.TrimSpace(asString(vm["key"]))
				if key == "" {
					continue
				}
				label := strings.TrimSpace(asString(vm["label"]))
				if label == "" {
					label = key
				}
				vtype := asString(vm["type"])
				switch vtype {
				case "text", "number", "file", "path", "select":
				default:
					vtype = "text"
				}
				req := true
				if b, ok := vm["required"].(bool); ok {
					req = b
				}
				defVal := vm["defaultValue"]
				if defVal == nil {
					defVal = ""
				}
				opts := []string{}
				if rawOpts, ok := vm["options"].([]any); ok {
					for _, o := range rawOpts {
						opts = append(opts, asString(o))
					}
				}
				vars = append(vars, map[string]any{
					"key":          key,
					"label":        label,
					"type":         vtype,
					"required":     req,
					"defaultValue": defVal,
					"options":      opts,
				})
			}
		}
		data["variables"] = vars
	case "end":
		outputs := []map[string]any{}
		if rawOuts, ok := data["outputs"].([]any); ok {
			for _, item := range rawOuts {
				om, ok := item.(map[string]any)
				if !ok || om == nil {
					continue
				}
				key := strings.TrimSpace(asString(om["key"]))
				label := strings.TrimSpace(asString(om["label"]))
				if label == "" {
					label = key
				}
				outputs = append(outputs, map[string]any{
					"key":           key,
					"label":         label,
					"valueTemplate": asString(om["valueTemplate"]),
				})
			}
		}
		data["outputs"] = outputs
	case "classifier":
		data["input"] = asString(data["input"])
		data["instruction"] = asString(data["instruction"])
		classes := []map[string]any{}
		if rawClasses, ok := data["classes"].([]any); ok {
			for idx, item := range rawClasses {
				cm, _ := item.(map[string]any)
				cid := asString(cm["id"])
				if cid == "" {
					cid = fmt.Sprintf("c%d", idx+1)
				}
				classes = append(classes, map[string]any{
					"id":          cid,
					"name":        asString(cm["name"]),
					"description": asString(cm["description"]),
				})
			}
		}
		data["classes"] = classes
	case "if_else":
		branches := []map[string]any{}
		if rawBranches, ok := data["branches"].([]any); ok {
			for idx, item := range rawBranches {
				bm, _ := item.(map[string]any)
				bid := asString(bm["id"])
				if bid == "" {
					bid = fmt.Sprintf("branch_%d", idx+1)
				}
				label := asString(bm["label"])
				if label == "" {
					if idx == 0 {
						label = "IF"
					} else {
						label = fmt.Sprintf("ELIF %d", idx)
					}
				}
				logic := "and"
				if asString(bm["logic"]) == "or" {
					logic = "or"
				}
				conds := []map[string]any{}
				if rawConds, ok := bm["conditions"].([]any); ok {
					for _, cItem := range rawConds {
						cm, _ := cItem.(map[string]any)
						op := asString(cm["operator"])
						if op == "" {
							op = "equals"
						}
						conds = append(conds, map[string]any{
							"variable": asString(cm["variable"]),
							"operator": op,
							"value":    asString(cm["value"]),
						})
					}
				}
				branches = append(branches, map[string]any{
					"id":         bid,
					"label":      label,
					"logic":      logic,
					"conditions": conds,
				})
			}
		}
		data["branches"] = branches
	case "tail":
		data["source"] = asString(data["source"])
		if data["lines"] == nil {
			data["lines"] = 100
		}
	case "delay":
		if data["seconds"] == nil {
			data["seconds"] = 5
		}
	case "http":
		method := strings.ToUpper(asString(data["method"]))
		if !ValidHTTPMethods[method] {
			method = "GET"
		}
		data["method"] = method
		data["url"] = asString(data["url"])
		headers := []map[string]any{}
		if rawHdrs, ok := data["headers"].([]any); ok {
			for _, hItem := range rawHdrs {
				hm, _ := hItem.(map[string]any)
				headers = append(headers, map[string]any{
					"key":   asString(hm["key"]),
					"value": asString(hm["value"]),
				})
			}
		} else if hdrMap, ok := data["headers"].(map[string]any); ok {
			for k, v := range hdrMap {
				headers = append(headers, map[string]any{
					"key":   k,
					"value": asString(v),
				})
			}
		}
		data["headers"] = headers
		bodyType := asString(data["bodyType"])
		if bodyType != "none" && bodyType != "json" && bodyType != "text" {
			bodyType = "none"
		}
		data["bodyType"] = bodyType
		data["body"] = asString(data["body"])
		tSec := asFloat(data["timeoutSec"], 30)
		if tSec <= 0 {
			tSec = 30
		}
		data["timeoutSec"] = tSec
	}

	return WorkflowNode{ID: id, Type: nodeType, Position: pos, Data: data}
}

func normalizeWorkflowEdge(rawEdge map[string]any, index int) WorkflowEdge {
	source := asString(rawEdge["source"])
	target := asString(rawEdge["target"])
	sourceHandle := asString(rawEdge["sourceHandle"])
	if sourceHandle == "" {
		sourceHandle = "default"
	}
	targetHandle := asString(rawEdge["targetHandle"])
	if targetHandle == "" {
		targetHandle = "in"
	}
	id := asString(rawEdge["id"])
	if id == "" {
		id = fmt.Sprintf("e_%s_%s_%s_%d", source, sourceHandle, target, index)
	}
	return WorkflowEdge{
		ID:           id,
		Source:       source,
		SourceHandle: sourceHandle,
		Target:       target,
		TargetHandle: targetHandle,
	}
}

func MigrateLegacyTemplateJSON(raw json.RawMessage) (Workflow, bool) {
	var item map[string]any
	if err := json.Unmarshal(raw, &item); err != nil || item == nil {
		return Workflow{}, false
	}
	return MigrateLegacyTemplateMap(item)
}

func MigrateLegacyTemplateMap(item map[string]any) (Workflow, bool) {
	if item == nil {
		return Workflow{}, false
	}
	id := asString(item["id"])
	if id == "" {
		id = uuid.NewString()
	}
	updatedAt := asString(item["updatedAt"])
	if updatedAt == "" {
		updatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}

	if rawNodes, ok := item["nodes"].([]any); ok {
		nodes := make([]WorkflowNode, 0, len(rawNodes))
		for idx, n := range rawNodes {
			nm, _ := n.(map[string]any)
			nodes = append(nodes, normalizeWorkflowNode(nm, idx))
		}
		edges := []WorkflowEdge{}
		if rawEdges, ok := item["edges"].([]any); ok {
			for idx, e := range rawEdges {
				em, _ := e.(map[string]any)
				edges = append(edges, normalizeWorkflowEdge(em, idx))
			}
		}
		name := asString(item["name"])
		if name == "" {
			name = "未命名工作流"
		}
		return Workflow{
			ID:          id,
			Version:     2,
			Name:        name,
			Description: asString(item["description"]),
			ServerID:    asString(item["serverId"]),
			UpdatedAt:   updatedAt,
			Nodes:       nodes,
			Edges:       edges,
		}, true
	}

	rawSteps, ok := item["steps"].([]any)
	if !ok {
		return Workflow{}, false
	}

	varOrder := []string{}
	varMap := map[string]map[string]any{}
	collectParams := func(val string, isUploadSource bool) {
		if val == "" {
			return
		}
		matches := legacyTokenRe.FindAllStringSubmatch(val, -1)
		for _, m := range matches {
			key := strings.TrimSpace(m[1])
			if key == "" {
				continue
			}
			existing, ok := varMap[key]
			if !ok {
				t := "text"
				if isUploadSource {
					t = "file"
				}
				varMap[key] = map[string]any{
					"key":          key,
					"label":        key,
					"type":         t,
					"required":     true,
					"defaultValue": "",
					"options":      []string{},
				}
				varOrder = append(varOrder, key)
			} else if isUploadSource {
				existing["type"] = "file"
			}
		}
	}

	for _, st := range rawSteps {
		sm, ok := st.(map[string]any)
		if !ok || sm == nil {
			continue
		}
		op := asString(sm["op"])
		collectParams(asString(sm["source"]), op == "upload")
		collectParams(asString(sm["dest"]), false)
		collectParams(asString(sm["command"]), false)
	}

	startVars := make([]any, 0, len(varOrder))
	for _, k := range varOrder {
		startVars = append(startVars, varMap[k])
	}
	startNode := normalizeWorkflowNode(map[string]any{
		"id":       "start",
		"type":     "start",
		"position": map[string]any{"x": 80, "y": 180},
		"data":     map[string]any{"title": "开始", "variables": startVars},
	}, 0)

	stepNodes := make([]WorkflowNode, 0, len(rawSteps))
	for idx, st := range rawSteps {
		sm, _ := st.(map[string]any)
		op := asString(sm["op"])
		if op == "" {
			op = "command"
		}
		title := DefaultNodeTitles[op]
		if title == "" {
			title = op
		}
		data := map[string]any{"title": title}
		switch op {
		case "command":
			data["command"] = asString(sm["command"])
			data["cwd"] = ""
			data["timeoutSec"] = 300
		case "tail":
			data["source"] = asString(sm["source"])
			if sm["lines"] != nil {
				data["lines"] = sm["lines"]
			} else {
				data["lines"] = 100
			}
		default:
			data["source"] = asString(sm["source"])
			data["dest"] = asString(sm["dest"])
		}
		stepNodes = append(stepNodes, normalizeWorkflowNode(map[string]any{
			"id":       fmt.Sprintf("step_%d", idx+1),
			"type":     op,
			"position": map[string]any{"x": 80 + (idx+1)*320, "y": 180},
			"data":     data,
		}, idx+1))
	}

	endOutputs := []any{}
	if len(stepNodes) > 0 {
		last := stepNodes[len(stepNodes)-1]
		defField := "dest"
		switch last.Type {
		case "tail", "command":
			defField = "output"
		case "upload":
			defField = "remotePath"
		}
		endOutputs = append(endOutputs, map[string]any{
			"key":           "result",
			"label":         "执行结果",
			"valueTemplate": fmt.Sprintf("{{#%s.%s#}}", last.ID, defField),
		})
	}
	endNode := normalizeWorkflowNode(map[string]any{
		"id":       "end",
		"type":     "end",
		"position": map[string]any{"x": 80 + (len(stepNodes)+1)*320, "y": 180},
		"data":     map[string]any{"title": "结束", "outputs": endOutputs},
	}, len(stepNodes)+1)

	allNodes := make([]WorkflowNode, 0, len(stepNodes)+2)
	allNodes = append(allNodes, startNode)
	allNodes = append(allNodes, stepNodes...)
	allNodes = append(allNodes, endNode)

	edges := make([]WorkflowEdge, 0, len(allNodes)-1)
	for i := 0; i < len(allNodes)-1; i++ {
		edges = append(edges, normalizeWorkflowEdge(map[string]any{
			"id":           fmt.Sprintf("e_%s_%s", allNodes[i].ID, allNodes[i+1].ID),
			"source":       allNodes[i].ID,
			"sourceHandle": "default",
			"target":       allNodes[i+1].ID,
			"targetHandle": "in",
		}, i))
	}

	name := asString(item["name"])
	if name == "" {
		name = "未命名工作流"
	}
	return Workflow{
		ID:          id,
		Version:     2,
		Name:        name,
		Description: "",
		ServerID:    asString(item["serverId"]),
		UpdatedAt:   updatedAt,
		Nodes:       allNodes,
		Edges:       edges,
	}, true
}

func GetReachableNodeIDs(wf Workflow) map[string]bool {
	var startID string
	for _, n := range wf.Nodes {
		if n.Type == "start" {
			startID = n.ID
			break
		}
	}
	visited := map[string]bool{}
	if startID == "" {
		return visited
	}
	adj := map[string][]string{}
	for _, e := range wf.Edges {
		adj[e.Source] = append(adj[e.Source], e.Target)
	}
	visited[startID] = true
	queue := []string{startID}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		for _, next := range adj[id] {
			if !visited[next] {
				visited[next] = true
				queue = append(queue, next)
			}
		}
	}
	return visited
}

func WorkflowNeedsSsh(wf Workflow) bool {
	reachable := GetReachableNodeIDs(wf)
	for _, n := range wf.Nodes {
		if reachable[n.ID] && SSHNodeTypeSet[n.Type] {
			return true
		}
	}
	return false
}

func ValidateWorkflow(wf Workflow, servers []ServerRecord) error {
	if strings.TrimSpace(wf.Name) == "" {
		return errors.New("请填写工作流名称")
	}
	if wf.ServerID != "" && len(servers) > 0 {
		found := false
		for _, s := range servers {
			if s.ID == wf.ServerID {
				found = true
				break
			}
		}
		if !found {
			return errors.New("请选择有效的绑定服务器")
		}
	}
	if len(wf.Nodes) == 0 {
		return errors.New("工作流缺少节点")
	}

	nodeMap := map[string]WorkflowNode{}
	startCount := 0
	for _, node := range wf.Nodes {
		if node.ID == "" {
			return errors.New("工作流包含无效节点")
		}
		if _, dup := nodeMap[node.ID]; dup {
			return fmt.Errorf("工作流存在重复节点 ID：%s", node.ID)
		}
		if !NodeTypeSet[node.Type] {
			return fmt.Errorf("不支持的节点类型：%s", node.Type)
		}
		if node.Type == "start" {
			startCount++
		}
		if node.Type == "classifier" {
			hasValidClass := false
			if classes, ok := node.Data["classes"].([]map[string]any); ok {
				for _, c := range classes {
					if strings.TrimSpace(asString(c["name"])) != "" {
						hasValidClass = true
						break
					}
				}
			} else if classesAny, ok := node.Data["classes"].([]any); ok {
				for _, item := range classesAny {
					if cm, ok := item.(map[string]any); ok && strings.TrimSpace(asString(cm["name"])) != "" {
						hasValidClass = true
						break
					}
				}
			}
			if !hasValidClass {
				title := asString(node.Data["title"])
				if title == "" {
					title = "意图识别"
				}
				return fmt.Errorf("节点「%s」至少需要配置一个有效的意图分类", title)
			}
		}
		if node.Type == "command" && strings.ContainsRune(asString(node.Data["command"]), 0) {
			title := asString(node.Data["title"])
			if title == "" {
				title = "自定义命令"
			}
			return fmt.Errorf("节点「%s」包含无效字符", title)
		}
		nodeMap[node.ID] = node
	}

	if startCount == 0 {
		return errors.New("工作流必须包含一个「开始」节点")
	}
	if startCount > 1 {
		return errors.New("工作流只能包含一个「开始」节点")
	}

	handleUsage := map[string]bool{}
	adj := map[string][]string{}
	indegree := map[string]int{}
	for id := range nodeMap {
		indegree[id] = 0
	}

	for _, edge := range wf.Edges {
		src, okSrc := nodeMap[edge.Source]
		_, okDst := nodeMap[edge.Target]
		if !okSrc || !okDst {
			return errors.New("工作流连线指向了不存在的节点")
		}
		if edge.Source == edge.Target {
			return errors.New("节点不能连接到自身")
		}
		if src.Type == "end" {
			return errors.New("「结束」节点不能再连接下游节点")
		}
		sh := edge.SourceHandle
		if sh == "" {
			sh = "default"
		}
		handleKey := edge.Source + "::" + sh
		if handleUsage[handleKey] {
			return errors.New("同一出口桩只能连接一条分支")
		}
		handleUsage[handleKey] = true
		adj[edge.Source] = append(adj[edge.Source], edge.Target)
		indegree[edge.Target]++
	}

	var queue []string
	for id, deg := range indegree {
		if deg == 0 {
			queue = append(queue, id)
		}
	}
	visitedCount := 0
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		visitedCount++
		for _, next := range adj[id] {
			indegree[next]--
			if indegree[next] == 0 {
				queue = append(queue, next)
			}
		}
	}
	if visitedCount != len(nodeMap) {
		return errors.New("工作流存在循环连线，请检查节点连接")
	}
	return nil
}

func EvaluateCondition(cond map[string]any, contextMap map[string]any) (bool, error) {
	rawVar := strings.TrimSpace(asString(cond["variable"]))
	var rawLeft any
	if strings.HasPrefix(rawVar, "{{") {
		rawLeft = ResolveSingleRef(rawVar, contextMap)
	} else if strings.Contains(rawVar, ".") {
		rawLeft = getByPath(contextMap, rawVar)
	} else if startMap, ok := contextMap["start"].(map[string]any); ok && startMap != nil {
		rawLeft = startMap[rawVar]
	}

	leftStr := stringifyValue(rawLeft)
	rightStr := ResolveTemplate(asString(cond["value"]), contextMap)
	op := asString(cond["operator"])
	if op == "" {
		op = "equals"
	}

	switch op {
	case "contains":
		return strings.Contains(leftStr, rightStr), nil
	case "not_contains":
		return !strings.Contains(leftStr, rightStr), nil
	case "equals":
		return leftStr == rightStr, nil
	case "not_equals":
		return leftStr != rightStr, nil
	case "regex":
		re, err := regexp.Compile(rightStr)
		if err != nil {
			return false, errors.New("条件分支正则表达式无效：" + err.Error())
		}
		return re.MatchString(leftStr), nil
	case "gt", "lt", "gte", "lte":
		if strings.TrimSpace(leftStr) == "" || strings.TrimSpace(rightStr) == "" {
			return false, nil
		}
		a, errA := strconv.ParseFloat(strings.TrimSpace(leftStr), 64)
		b, errB := strconv.ParseFloat(strings.TrimSpace(rightStr), 64)
		if errA != nil || errB != nil {
			return false, nil
		}
		switch op {
		case "gt":
			return a > b, nil
		case "lt":
			return a < b, nil
		case "gte":
			return a >= b, nil
		default:
			return a <= b, nil
		}
	case "empty":
		return rawLeft == nil || strings.TrimSpace(leftStr) == "", nil
	case "not_empty":
		return rawLeft != nil && strings.TrimSpace(leftStr) != "", nil
	case "is_true":
		trimmed := strings.ToLower(strings.TrimSpace(leftStr))
		return rawLeft == true || trimmed == "true" || trimmed == "1", nil
	case "is_false":
		trimmed := strings.ToLower(strings.TrimSpace(leftStr))
		return rawLeft == false || trimmed == "false" || trimmed == "0" || trimmed == "", nil
	default:
		return false, fmt.Errorf("不支持的条件操作符：%s", op)
	}
}

func EvaluateIfElse(node WorkflowNode, contextMap map[string]any) (string, string, error) {
	var branches []map[string]any
	if typed, ok := node.Data["branches"].([]map[string]any); ok {
		branches = typed
	} else if rawList, ok := node.Data["branches"].([]any); ok {
		for _, item := range rawList {
			if m, ok := item.(map[string]any); ok {
				branches = append(branches, m)
			}
		}
	}

	for _, branch := range branches {
		var conds []map[string]any
		if typed, ok := branch["conditions"].([]map[string]any); ok {
			conds = typed
		} else if rawConds, ok := branch["conditions"].([]any); ok {
			for _, c := range rawConds {
				if m, ok := c.(map[string]any); ok {
					conds = append(conds, m)
				}
			}
		}
		if len(conds) == 0 {
			continue
		}
		useOr := asString(branch["logic"]) == "or"
		matched := !useOr
		for _, c := range conds {
			res, err := EvaluateCondition(c, contextMap)
			if err != nil {
				return "", "", err
			}
			if useOr && res {
				matched = true
				break
			}
			if !useOr && !res {
				matched = false
				break
			}
		}
		if matched {
			id := asString(branch["id"])
			label := asString(branch["label"])
			if label == "" {
				label = id
			}
			return id, label, nil
		}
	}
	return "else", "ELSE", nil
}

type WorkflowDeps struct {
	Exec            func(session *SSHSession, command string, opts execOptions) (execResult, error)
	Transfer        func(session *SSHSession, source, dest string, upload bool, meta *transferMeta) error
	Exists          func(session *SSHSession, remotePath string) (bool, error)
	EnsureRemoteDir func(session *SSHSession, dir string) error
	RenameRemote    func(session *SSHSession, src, dest string) error
	TerminalOutput  func(session *SSHSession, text string)
	WriteShellCR    func(session *SSHSession)
	CallModel       func(messages []ChatMessage, modelOverride string) (string, error)
	HTTPClient      *http.Client
}

type activeWorkflowRun struct {
	runID     string
	sessionID string
	ctx       context.Context
	cancel    context.CancelFunc

	mu         sync.Mutex
	stopped    bool
	activeSess *ssh.Session
	approval   *assistantApprovalState
}

type WorkflowEngine struct {
	deps       WorkflowDeps
	mu         sync.Mutex
	activeRuns map[string]*activeWorkflowRun
}

func NewWorkflowEngine(deps WorkflowDeps) *WorkflowEngine {
	if deps.HTTPClient == nil {
		deps.HTTPClient = &http.Client{
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &WorkflowEngine{
		deps:       deps,
		activeRuns: make(map[string]*activeWorkflowRun),
	}
}

func (e *WorkflowEngine) StopWorkflow(runID string) bool {
	e.mu.Lock()
	run := e.activeRuns[runID]
	e.mu.Unlock()
	if run == nil {
		return false
	}

	run.mu.Lock()
	run.stopped = true
	approval := run.approval
	sess := run.activeSess
	run.mu.Unlock()

	run.cancel()
	if approval != nil {
		approval.finish(false)
	}
	if sess != nil {
		_ = sess.Signal(ssh.SIGINT)
		_ = sess.Close()
	}
	return true
}

func (e *WorkflowEngine) StopOwnerWorkflows() {
	e.mu.Lock()
	ids := make([]string, 0, len(e.activeRuns))
	for id := range e.activeRuns {
		ids = append(ids, id)
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.StopWorkflow(id)
	}
}

func (e *WorkflowEngine) StopSessionWorkflows(sessionID string) {
	if sessionID == "" {
		return
	}
	e.mu.Lock()
	var ids []string
	for id, run := range e.activeRuns {
		if run.sessionID == sessionID {
			ids = append(ids, id)
		}
	}
	e.mu.Unlock()
	for _, id := range ids {
		e.StopWorkflow(id)
	}
}

func (e *WorkflowEngine) ApproveWorkflow(runID, token string, approved bool) (bool, error) {
	e.mu.Lock()
	run := e.activeRuns[runID]
	e.mu.Unlock()
	if run == nil {
		return false, errors.New("此人工确认请求已失效")
	}
	run.mu.Lock()
	approval := run.approval
	run.mu.Unlock()
	if approval == nil || approval.token != token {
		return false, errors.New("此人工确认请求已失效")
	}
	approval.finish(approved)
	return true, nil
}

type WorkflowExecuteOptions struct {
	RunID    string
	Workflow Workflow
	Inputs   map[string]any
	Session  *SSHSession
	Emit     func(map[string]any)
}

type nodeOutcome struct {
	output       map[string]any
	nextHandle   string
	canceled     bool
	finalOutputs map[string]any
}

type commandNodeError struct {
	err      error
	output   string
	exitCode *int
	signal   string
}

func (e *commandNodeError) Error() string { return e.err.Error() }

type httpNodeError struct {
	err        error
	httpResult map[string]any
}

func (e *httpNodeError) Error() string { return e.err.Error() }

func (e *WorkflowEngine) runNodeByType(
	node WorkflowNode,
	contextMap map[string]any,
	run *activeWorkflowRun,
	session *SSHSession,
	stepIndex int,
	emitEvent func(string, map[string]any),
) (nodeOutcome, error) {
	data := node.Data
	switch node.Type {
	case "start":
		startMap, _ := contextMap["start"].(map[string]any)
		return nodeOutcome{output: startMap, nextHandle: "default"}, nil

	case "end":
		result := map[string]any{}
		if rawOuts, ok := data["outputs"].([]map[string]any); ok {
			for _, item := range rawOuts {
				key := strings.TrimSpace(asString(item["key"]))
				if key == "" {
					continue
				}
				result[key] = ResolveSingleRef(item["valueTemplate"], contextMap)
			}
		} else if rawOutsAny, ok := data["outputs"].([]any); ok {
			for _, raw := range rawOutsAny {
				item, _ := raw.(map[string]any)
				key := strings.TrimSpace(asString(item["key"]))
				if key == "" {
					continue
				}
				result[key] = ResolveSingleRef(item["valueTemplate"], contextMap)
			}
		}
		return nodeOutcome{output: result, nextHandle: "", finalOutputs: result}, nil

	case "upload":
		source := strings.TrimSpace(ResolveTemplate(asString(data["source"]), contextMap))
		rawDest := strings.TrimSpace(ResolveTemplate(asString(data["dest"]), contextMap))
		info, statErr := os.Stat(source)
		if source == "" || !filepath.IsAbs(source) || statErr != nil || info.IsDir() {
			msg := source
			if msg == "" {
				msg = "未选择"
			}
			return nodeOutcome{}, errors.New("本地源文件不可用：" + msg)
		}
		filename := basenameAny(source)
		normDest, err := absoluteRemotePath(rawDest)
		if err != nil {
			return nodeOutcome{}, err
		}
		remotePath := normDest
		if strings.HasSuffix(normDest, "/") {
			remotePath = path.Join(normDest, filename)
		}
		emitEvent("node-progress", map[string]any{
			"runId":         run.runID,
			"nodeId":        node.ID,
			"label":         "准备上传 " + filename,
			"bytes":         0,
			"size":          0,
			"percent":       0,
			"indeterminate": true,
		})
		idx := stepIndex
		err = e.deps.Transfer(session, source, remotePath, true, &transferMeta{
			ctx:       run.ctx,
			jobID:     run.runID,
			stepIndex: &idx,
			nodeID:    node.ID,
			onProgress: func(b, total int64) {
				pct := 0
				if total > 0 {
					pct = int((b * 100) / total)
					if pct > 100 {
						pct = 100
					}
				}
				emitEvent("node-progress", map[string]any{
					"runId":         run.runID,
					"nodeId":        node.ID,
					"label":         "上传中 · " + filename,
					"bytes":         b,
					"size":          total,
					"percent":       pct,
					"indeterminate": total <= 0,
				})
			},
		})
		if err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{
			output:     map[string]any{"localPath": source, "remotePath": remotePath, "filename": filename, "ok": true},
			nextHandle: "default",
		}, nil

	case "move":
		src, err := absoluteRemotePath(strings.TrimSpace(ResolveTemplate(asString(data["source"]), contextMap)))
		if err != nil {
			return nodeOutcome{}, err
		}
		dst, err := absoluteRemotePath(strings.TrimSpace(ResolveTemplate(asString(data["dest"]), contextMap)))
		if err != nil {
			return nodeOutcome{}, err
		}
		existsSrc, err := e.deps.Exists(session, src)
		if err != nil {
			return nodeOutcome{}, err
		}
		if !existsSrc {
			return nodeOutcome{}, errors.New("远程源文件不存在 " + src)
		}
		existsDst, err := e.deps.Exists(session, dst)
		if err != nil {
			return nodeOutcome{}, err
		}
		if existsDst {
			return nodeOutcome{}, errors.New("目标文件已存在 " + dst)
		}
		if err := e.deps.RenameRemote(session, src, dst); err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{output: map[string]any{"source": src, "dest": dst, "ok": true}, nextHandle: "default"}, nil

	case "extract":
		src, err := absoluteRemotePath(strings.TrimSpace(ResolveTemplate(asString(data["source"]), contextMap)))
		if err != nil {
			return nodeOutcome{}, err
		}
		dst, err := absoluteRemotePath(strings.TrimSpace(ResolveTemplate(asString(data["dest"]), contextMap)))
		if err != nil {
			return nodeOutcome{}, err
		}
		existsSrc, err := e.deps.Exists(session, src)
		if err != nil {
			return nodeOutcome{}, err
		}
		if !existsSrc {
			return nodeOutcome{}, errors.New("远程归档文件不存在 " + src)
		}
		emitEvent("node-progress", map[string]any{
			"runId":         run.runID,
			"nodeId":        node.ID,
			"label":         "正在解压归档…",
			"indeterminate": true,
		})
		if err := e.deps.EnsureRemoteDir(session, dst); err != nil {
			return nodeOutcome{}, err
		}
		if _, err := e.deps.Exec(session, "python3 -c "+shellQuote(ExtractionScript)+" "+shellQuote(src)+" "+shellQuote(dst), execOptions{}); err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{output: map[string]any{"source": src, "dest": dst, "ok": true}, nextHandle: "default"}, nil

	case "tail":
		src, err := absoluteRemotePath(strings.TrimSpace(ResolveTemplate(asString(data["source"]), contextMap)))
		if err != nil {
			return nodeOutcome{}, err
		}
		existsSrc, err := e.deps.Exists(session, src)
		if err != nil {
			return nodeOutcome{}, err
		}
		if !existsSrc {
			return nodeOutcome{}, errors.New("远程日志文件不存在 " + src)
		}
		linesVal := int(asFloat(data["lines"], 100))
		lines, err := validateLogLines(linesVal)
		if err != nil {
			return nodeOutcome{}, err
		}
		res, err := e.deps.Exec(session, fmt.Sprintf("tail -n %d -- %s", lines, shellQuote(src)), execOptions{})
		if err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{
			output:     map[string]any{"source": src, "output": res.Output, "lines": lines, "ok": true},
			nextHandle: "default",
		}, nil

	case "command":
		cmd := strings.ReplaceAll(ResolveTemplate(asString(data["command"]), contextMap), "\r\n", "\n")
		if strings.TrimSpace(cmd) == "" || strings.ContainsRune(cmd, 0) {
			return nodeOutcome{}, errors.New("请输入有效的自定义命令")
		}
		cwdRaw := strings.TrimSpace(ResolveTemplate(asString(data["cwd"]), contextMap))
		cwd := session.ShellCwd
		if cwd == "" {
			cwd = "/"
		}
		if cwdRaw != "" {
			var err error
			cwd, err = absoluteRemotePath(cwdRaw)
			if err != nil {
				return nodeOutcome{}, err
			}
		}
		tSec := asFloat(data["timeoutSec"], 300)
		if tSec <= 0 {
			tSec = 300
		}
		if e.deps.TerminalOutput != nil {
			e.deps.TerminalOutput(session, "\r\n$ "+cmd+"\r\n")
		}
		res, execErr := func() (execResult, error) {
			defer func() {
				run.mu.Lock()
				run.activeSess = nil
				run.mu.Unlock()
				if e.deps.WriteShellCR != nil {
					e.deps.WriteShellCR(session)
				}
			}()
			return e.deps.Exec(session, "cd "+shellQuote(cwd)+" && { "+cmd+"\n}", execOptions{
				Structured: true,
				Timeout:    time.Duration(tSec * float64(time.Second)),
				OnSession: func(sshSess *ssh.Session) {
					run.mu.Lock()
					run.activeSess = sshSess
					stopped := run.stopped
					run.mu.Unlock()
					if stopped {
						_ = sshSess.Signal(ssh.SIGINT)
						_ = sshSess.Close()
					}
				},
				OnOutput: func(text string) {
					if e.deps.TerminalOutput != nil {
						normalized := strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\n", "\r\n")
						e.deps.TerminalOutput(session, normalized)
					}
					emitEvent("node-output", map[string]any{
						"runId":  run.runID,
						"nodeId": node.ID,
						"chunk":  text,
					})
				},
			})
		}()
		if execErr != nil {
			return nodeOutcome{}, execErr
		}
		ok := res.ExitCode != nil && *res.ExitCode == 0 && res.Signal == ""
		if !ok {
			msg := strings.TrimSpace(res.Output)
			if msg == "" {
				if res.Signal != "" {
					msg = "远程命令失败 " + res.Signal
				} else if res.ExitCode != nil {
					msg = fmt.Sprintf("远程命令失败 %d", *res.ExitCode)
				} else {
					msg = "远程命令失败"
				}
			}
			return nodeOutcome{}, &commandNodeError{
				err:      errors.New(msg),
				output:   res.Output,
				exitCode: res.ExitCode,
				signal:   res.Signal,
			}
		}
		return nodeOutcome{
			output:     map[string]any{"output": res.Output, "exitCode": 0, "signal": nil, "ok": true},
			nextHandle: "default",
		}, nil

	case "llm":
		sysPrompt := strings.TrimSpace(ResolveTemplate(asString(data["systemPrompt"]), contextMap))
		userPrompt := strings.TrimSpace(ResolveTemplate(asString(data["userPrompt"]), contextMap))
		if userPrompt == "" {
			return nodeOutcome{}, errors.New("AI 分析节点的提示词不能为空")
		}
		var msgs []ChatMessage
		if sysPrompt != "" {
			msgs = append(msgs, ChatMessage{Role: "system", Content: sysPrompt})
		}
		msgs = append(msgs, ChatMessage{Role: "user", Content: userPrompt})
		modelOverride := strings.TrimSpace(asString(data["model"]))
		emitEvent("node-progress", map[string]any{
			"runId":         run.runID,
			"nodeId":        node.ID,
			"label":         "正在调用 AI 模型…",
			"indeterminate": true,
		})
		text, err := e.deps.CallModel(msgs, modelOverride)
		if err != nil {
			return nodeOutcome{}, err
		}
		modelLabel := modelOverride
		if modelLabel == "" {
			modelLabel = "默认模型"
		}
		return nodeOutcome{output: map[string]any{"text": text, "model": modelLabel, "ok": true}, nextHandle: "default"}, nil

	case "classifier":
		var classes []map[string]any
		if typed, ok := data["classes"].([]map[string]any); ok {
			for _, c := range typed {
				if strings.TrimSpace(asString(c["name"])) != "" {
					classes = append(classes, c)
				}
			}
		} else if rawList, ok := data["classes"].([]any); ok {
			for _, item := range rawList {
				if cm, ok := item.(map[string]any); ok && strings.TrimSpace(asString(cm["name"])) != "" {
					classes = append(classes, cm)
				}
			}
		}
		if len(classes) == 0 {
			return nodeOutcome{}, errors.New("意图识别节点至少需要配置一个分类")
		}
		inputText := strings.TrimSpace(ResolveTemplate(asString(data["input"]), contextMap))
		instruction := strings.TrimSpace(ResolveTemplate(asString(data["instruction"]), contextMap))
		if inputText == "" {
			return nodeOutcome{}, errors.New("意图识别节点的输入内容不能为空")
		}
		classList := make([]map[string]any, 0, len(classes))
		for _, c := range classes {
			item := map[string]any{"id": asString(c["id"]), "name": asString(c["name"])}
			if desc := asString(c["description"]); desc != "" {
				item["description"] = desc
			}
			classList = append(classList, item)
		}
		emitEvent("node-progress", map[string]any{
			"runId":         run.runID,
			"nodeId":        node.ID,
			"label":         "正在识别意图…",
			"indeterminate": true,
		})
		sysContent := "你是工作流意图识别路由器。根据输入内容和可选分类列表，选择最匹配的一个分类。\n只返回严格 JSON：{\"classId\":\"分类id\",\"reason\":\"简短判断理由\"}。"
		if instruction != "" {
			sysContent += "\n补充判断指令：" + instruction
		}
		userBytes, _ := json.Marshal(map[string]any{"input": inputText, "classes": classList})
		raw, err := e.deps.CallModel([]ChatMessage{
			{Role: "system", Content: sysContent},
			{Role: "user", Content: string(userBytes)},
		}, "")
		if err != nil {
			return nodeOutcome{}, err
		}
		var parsed struct {
			ClassID   string `json:"classId"`
			ClassName string `json:"className"`
			Reason    string `json:"reason"`
		}
		if err := json.Unmarshal([]byte(stripCodeFence(raw)), &parsed); err != nil {
			return nodeOutcome{}, errors.New("意图识别模型未返回有效的 JSON")
		}
		var matched map[string]any
		targetLower := strings.ToLower(strings.TrimSpace(parsed.ClassID))
		if targetLower == "" {
			targetLower = strings.ToLower(strings.TrimSpace(parsed.ClassName))
		}
		for _, c := range classes {
			cid := asString(c["id"])
			cname := strings.ToLower(strings.TrimSpace(asString(c["name"])))
			if cid == parsed.ClassID || (targetLower != "" && cname == targetLower) {
				matched = c
				break
			}
		}
		if matched == nil {
			return nodeOutcome{}, errors.New("意图识别未能匹配到已配置的分类")
		}
		matchedID := asString(matched["id"])
		return nodeOutcome{
			output: map[string]any{
				"classId":   matchedID,
				"className": asString(matched["name"]),
				"reason":    parsed.Reason,
			},
			nextHandle: "class_" + matchedID,
		}, nil

	case "if_else":
		handle, label, err := EvaluateIfElse(node, contextMap)
		if err != nil {
			return nodeOutcome{}, err
		}
		return nodeOutcome{
			output:     map[string]any{"matchedBranch": handle, "matchedLabel": label},
			nextHandle: handle,
		}, nil

	case "delay":
		seconds := asFloat(data["seconds"], 0)
		if seconds <= 0 || seconds > 3600 {
			return nodeOutcome{}, errors.New("延时秒数应在 1 到 3600 之间")
		}
		started := time.Now()
		reportDelay := func() {
			elapsed := time.Since(started).Seconds()
			if elapsed > seconds {
				elapsed = seconds
			}
			elRounded := int(elapsed + 0.5)
			pct := int((elapsed/seconds)*100 + 0.5)
			if pct > 100 {
				pct = 100
			}
			emitEvent("node-progress", map[string]any{
				"runId":         run.runID,
				"nodeId":        node.ID,
				"label":         fmt.Sprintf("延时等待 %ds / %vs", elRounded, seconds),
				"elapsed":       elRounded,
				"total":         seconds,
				"percent":       pct,
				"indeterminate": false,
			})
		}
		reportDelay()
		timer := time.NewTimer(time.Duration(seconds * float64(time.Second)))
		ticker := time.NewTicker(1 * time.Second)
		defer timer.Stop()
		defer ticker.Stop()
		for {
			select {
			case <-run.ctx.Done():
				return nodeOutcome{}, errors.New("用户已停止工作流")
			case <-ticker.C:
				reportDelay()
			case <-timer.C:
				return nodeOutcome{output: map[string]any{"waitedSeconds": seconds}, nextHandle: "default"}, nil
			}
		}

	case "approval":
		title := strings.TrimSpace(ResolveTemplate(asString(data["title"]), contextMap))
		if title == "" {
			title = "人工确认"
		}
		msgRaw := asString(data["message"])
		if msgRaw == "" {
			msgRaw = "请确认是否继续执行后续步骤"
		}
		message := strings.TrimSpace(ResolveTemplate(msgRaw, contextMap))

		run.mu.Lock()
		alreadyStopped := run.stopped || run.ctx.Err() != nil
		run.mu.Unlock()
		if alreadyStopped {
			return nodeOutcome{canceled: true}, nil
		}

		token := uuid.NewString()
		approval := &assistantApprovalState{
			token: token,
			ch:    make(chan bool, 1),
		}
		run.mu.Lock()
		run.approval = approval
		run.mu.Unlock()

		emitEvent("node-approval", map[string]any{
			"runId":   run.runID,
			"nodeId":  node.ID,
			"token":   token,
			"title":   title,
			"message": message,
		})

		timer := time.NewTimer(10 * time.Minute)
		var accepted bool
		select {
		case accepted = <-approval.ch:
			timer.Stop()
		case <-run.ctx.Done():
			timer.Stop()
			approval.finish(false)
			accepted = false
		case <-timer.C:
			approval.finish(false)
			accepted = false
		}

		run.mu.Lock()
		run.approval = nil
		if !accepted {
			run.stopped = true
		}
		run.mu.Unlock()

		if !accepted {
			return nodeOutcome{canceled: true}, nil
		}
		return nodeOutcome{
			output:     map[string]any{"approved": true, "decidedAt": time.Now().UTC().Format(time.RFC3339Nano)},
			nextHandle: "default",
		}, nil

	case "template":
		text := ResolveTemplate(asString(data["content"]), contextMap)
		return nodeOutcome{output: map[string]any{"text": text}, nextHandle: "default"}, nil

	case "http":
		method := strings.ToUpper(asString(data["method"]))
		if method == "" {
			method = "GET"
		}
		if !ValidHTTPMethods[method] {
			return nodeOutcome{}, errors.New("不支持的 HTTP 方法：" + method)
		}
		urlStr := strings.TrimSpace(ResolveTemplate(asString(data["url"]), contextMap))
		if urlStr == "" {
			return nodeOutcome{}, errors.New("请填写 HTTP 请求地址")
		}
		u, err := url.Parse(urlStr)
		if err != nil || u.Host == "" {
			return nodeOutcome{}, errors.New("HTTP 请求地址无效：" + urlStr)
		}
		if u.Scheme != "http" && u.Scheme != "https" {
			return nodeOutcome{}, errors.New("HTTP 请求仅支持 http 或 https 协议")
		}

		headers := map[string]string{}
		if rawHdrs, ok := data["headers"].([]map[string]any); ok {
			for _, h := range rawHdrs {
				k := strings.TrimSpace(asString(h["key"]))
				if k != "" {
					headers[k] = ResolveTemplate(asString(h["value"]), contextMap)
				}
			}
		} else if rawHdrsAny, ok := data["headers"].([]any); ok {
			for _, item := range rawHdrsAny {
				hm, _ := item.(map[string]any)
				k := strings.TrimSpace(asString(hm["key"]))
				if k != "" {
					headers[k] = ResolveTemplate(asString(hm["value"]), contextMap)
				}
			}
		}

		bodyType := asString(data["bodyType"])
		var reqBody io.Reader
		if method != "GET" && method != "HEAD" && bodyType != "" && bodyType != "none" {
			bodyText := ResolveTemplate(asString(data["body"]), contextMap)
			reqBody = bytes.NewBufferString(bodyText)
			if bodyType == "json" {
				hasCT := false
				for k := range headers {
					if strings.EqualFold(k, "content-type") {
						hasCT = true
						break
					}
				}
				if !hasCT {
					headers["Content-Type"] = "application/json"
				}
			}
		}

		tSec := asFloat(data["timeoutSec"], 30)
		if tSec <= 0 {
			tSec = 30
		}
		reqCtx, reqCancel := context.WithTimeout(run.ctx, time.Duration(tSec*float64(time.Second)))
		defer reqCancel()

		emitEvent("node-progress", map[string]any{
			"runId":         run.runID,
			"nodeId":        node.ID,
			"label":         fmt.Sprintf("正在请求 %s %s", method, u.Host),
			"indeterminate": true,
		})

		req, err := http.NewRequestWithContext(reqCtx, method, u.String(), reqBody)
		if err != nil {
			return nodeOutcome{}, err
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		resp, err := e.deps.HTTPClient.Do(req)
		if err != nil {
			return nodeOutcome{}, err
		}
		defer resp.Body.Close()

		respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 4*1024*1024))
		if err != nil {
			return nodeOutcome{}, err
		}
		respHeaders := map[string]string{}
		for k, vals := range resp.Header {
			respHeaders[strings.ToLower(k)] = strings.Join(vals, ", ")
		}
		okStatus := resp.StatusCode >= 200 && resp.StatusCode < 300
		errStr := ""
		if !okStatus {
			errStr = fmt.Sprintf("HTTP %d", resp.StatusCode)
		}
		output := map[string]any{
			"status":  resp.StatusCode,
			"ok":      okStatus,
			"body":    string(respBytes),
			"headers": respHeaders,
			"error":   errStr,
		}
		if !okStatus {
			return nodeOutcome{}, &httpNodeError{
				err:        fmt.Errorf("HTTP 请求返回状态码 %d", resp.StatusCode),
				httpResult: output,
			}
		}
		return nodeOutcome{output: output, nextHandle: "default"}, nil

	default:
		return nodeOutcome{}, errors.New("未知节点类型：" + node.Type)
	}
}

func (e *WorkflowEngine) RunWorkflow(opts WorkflowExecuteOptions) (HistoryItem, error) {
	wf := opts.Workflow
	if err := ValidateWorkflow(wf, nil); err != nil {
		return HistoryItem{}, err
	}

	needsSSH := WorkflowNeedsSsh(wf)
	if wf.ServerID != "" {
		if opts.Session == nil || opts.Session.Closed {
			return HistoryItem{}, errors.New("请先连接此工作流绑定的服务器")
		}
		if wf.ServerID != opts.Session.Server.ID {
			return HistoryItem{}, errors.New("此工作流仅可在绑定的服务器上运行")
		}
	} else if needsSSH {
		if opts.Session == nil || opts.Session.Closed {
			return HistoryItem{}, errors.New("请先连接目标服务器")
		}
	}

	nodeMap := map[string]WorkflowNode{}
	var startNode WorkflowNode
	for _, n := range wf.Nodes {
		nodeMap[n.ID] = n
		if n.Type == "start" {
			startNode = n
		}
	}

	resolvedInputs := map[string]any{}
	var startVars []map[string]any
	if typed, ok := startNode.Data["variables"].([]map[string]any); ok {
		startVars = typed
	} else if rawList, ok := startNode.Data["variables"].([]any); ok {
		for _, item := range rawList {
			if m, ok := item.(map[string]any); ok {
				startVars = append(startVars, m)
			}
		}
	}
	for _, v := range startVars {
		key := asString(v["key"])
		label := asString(v["label"])
		if label == "" {
			label = key
		}
		vtype := asString(v["type"])
		req := true
		if b, ok := v["required"].(bool); ok {
			req = b
		}
		incoming, hasIncoming := opts.Inputs[key]
		var val any
		if hasIncoming && incoming != nil && stringifyValue(incoming) != "" {
			val = incoming
		} else if v["defaultValue"] != nil {
			val = v["defaultValue"]
		} else {
			val = ""
		}
		if req && strings.TrimSpace(stringifyValue(val)) == "" {
			return HistoryItem{}, fmt.Errorf("请填写必填参数「%s」", label)
		}
		if vtype == "number" && strings.TrimSpace(stringifyValue(val)) != "" {
			if num, err := strconv.ParseFloat(strings.TrimSpace(stringifyValue(val)), 64); err == nil {
				val = num
			}
		}
		resolvedInputs[key] = val
		if vtype == "file" {
			resolvedInputs[key+":filename"] = basenameAny(stringifyValue(val))
		}
	}
	for k, v := range opts.Inputs {
		if _, exists := resolvedInputs[k]; !exists {
			resolvedInputs[k] = v
		}
	}

	edgeByHandle := map[string]WorkflowEdge{}
	for _, edge := range wf.Edges {
		sh := edge.SourceHandle
		if sh == "" {
			sh = "default"
		}
		edgeByHandle[edge.Source+"::"+sh] = edge
	}

	runID := opts.RunID
	if runID == "" {
		runID = uuid.NewString()
	}
	ctx, cancel := context.WithCancel(context.Background())
	sessionID := ""
	if opts.Session != nil {
		sessionID = opts.Session.ID
	}
	run := &activeWorkflowRun{
		runID:     runID,
		sessionID: sessionID,
		ctx:       ctx,
		cancel:    cancel,
	}

	e.mu.Lock()
	e.activeRuns[runID] = run
	e.mu.Unlock()

	defer func() {
		cancel()
		e.mu.Lock()
		delete(e.activeRuns, runID)
		e.mu.Unlock()
	}()

	startedAt := time.Now().UTC().Format(time.RFC3339Nano)
	runStart := time.Now()
	emitEvent := func(kind string, payload map[string]any) {
		if opts.Emit == nil {
			return
		}
		out := map[string]any{"kind": kind}
		for k, v := range payload {
			out[k] = v
		}
		opts.Emit(out)
	}

	contextMap := map[string]any{"start": resolvedInputs}
	trace := []WorkflowTraceItem{}
	executedIDs := map[string]bool{}
	finalOutputs := map[string]any{}
	status := "completed"
	runError := ""

	emitEvent("run-start", map[string]any{
		"runId":        runID,
		"workflowId":   wf.ID,
		"workflowName": wf.Name,
		"startedAt":    startedAt,
		"inputs":       resolvedInputs,
	})

	func() {
		currentNode := &startNode
		stepsExecuted := 0

		for currentNode != nil {
			run.mu.Lock()
			stopped := run.stopped || run.ctx.Err() != nil
			run.mu.Unlock()
			if stopped {
				status = "canceled"
				break
			}
			stepsExecuted++
			if stepsExecuted > MaxWorkflowSteps {
				status = "failed"
				runError = fmt.Sprintf("工作流执行超过最大步数限制（%d 步）", MaxWorkflowSteps)
				break
			}

			nodeStart := time.Now()
			nodeTitle := asString(currentNode.Data["title"])
			if nodeTitle == "" {
				nodeTitle = DefaultNodeTitles[currentNode.Type]
			}
			if nodeTitle == "" {
				nodeTitle = currentNode.Type
			}
			executedIDs[currentNode.ID] = true

			emitEvent("node-start", map[string]any{
				"runId":     runID,
				"nodeId":    currentNode.ID,
				"type":      currentNode.Type,
				"title":     nodeTitle,
				"startedAt": nodeStart.UTC().Format(time.RFC3339Nano),
			})

			outcome, err := e.runNodeByType(*currentNode, contextMap, run, opts.Session, stepsExecuted-1, emitEvent)
			nodeStatus := "success"
			nodeError := ""
			nextHandle := "default"
			nodeOutput := map[string]any{}

			if err == nil {
				if outcome.canceled {
					nodeStatus = "canceled"
					nodeOutput = map[string]any{"canceled": true}
					status = "canceled"
					nextHandle = ""
				} else {
					if outcome.output != nil {
						nodeOutput = outcome.output
					}
					nextHandle = outcome.nextHandle
					if outcome.finalOutputs != nil {
						finalOutputs = outcome.finalOutputs
					}
				}
			} else {
				run.mu.Lock()
				wasStopped := run.stopped || run.ctx.Err() != nil
				run.mu.Unlock()

				if wasStopped {
					nodeStatus = "canceled"
					nodeError = "工作流已停止"
					status = "canceled"
					nextHandle = ""
				} else {
					contOnErr, _ := currentNode.Data["continueOnError"].(bool)
					nodeStatus = "error"
					nodeError = err.Error()
					if httpErr, ok := err.(*httpNodeError); ok && httpErr.httpResult != nil {
						nodeOutput = httpErr.httpResult
					} else if cmdErr, ok := err.(*commandNodeError); ok {
						var ec any = nil
						if cmdErr.exitCode != nil {
							ec = *cmdErr.exitCode
						}
						nodeOutput = map[string]any{
							"ok":       false,
							"error":    err.Error(),
							"output":   cmdErr.output,
							"exitCode": ec,
							"signal":   cmdErr.signal,
						}
					} else {
						nodeOutput = map[string]any{
							"ok":       false,
							"error":    err.Error(),
							"output":   "",
							"exitCode": nil,
						}
					}

					if ContinueOnErrorTypeSet[currentNode.Type] && contOnErr {
						nextHandle = "default"
					} else {
						dur := time.Since(nodeStart).Milliseconds()
						contextMap[currentNode.ID] = nodeOutput
						trace = append(trace, WorkflowTraceItem{
							NodeID:   currentNode.ID,
							Type:     currentNode.Type,
							Title:    nodeTitle,
							Status:   nodeStatus,
							Duration: dur,
							Output:   nodeOutput,
							Error:    nodeError,
						})
						emitEvent("node-end", map[string]any{
							"runId":      runID,
							"nodeId":     currentNode.ID,
							"status":     nodeStatus,
							"duration":   dur,
							"output":     nodeOutput,
							"error":      nodeError,
							"nextHandle": nil,
						})
						status = "failed"
						runError = err.Error()
						break
					}
				}
			}

			dur := time.Since(nodeStart).Milliseconds()
			contextMap[currentNode.ID] = nodeOutput
			trace = append(trace, WorkflowTraceItem{
				NodeID:   currentNode.ID,
				Type:     currentNode.Type,
				Title:    nodeTitle,
				Status:   nodeStatus,
				Duration: dur,
				Output:   nodeOutput,
				Error:    nodeError,
			})
			var nextHandlePayload any = nil
			if nextHandle != "" {
				nextHandlePayload = nextHandle
			}
			emitEvent("node-end", map[string]any{
				"runId":      runID,
				"nodeId":     currentNode.ID,
				"status":     nodeStatus,
				"duration":   dur,
				"output":     nodeOutput,
				"error":      nodeError,
				"nextHandle": nextHandlePayload,
			})

			if status == "canceled" || nextHandle == "" {
				break
			}
			nextEdge, ok := edgeByHandle[currentNode.ID+"::"+nextHandle]
			if !ok {
				currentNode = nil
			} else {
				nxt := nodeMap[nextEdge.Target]
				currentNode = &nxt
			}
		}
	}()

	skipped := []string{}
	for _, n := range wf.Nodes {
		if !executedIDs[n.ID] {
			skipped = append(skipped, n.ID)
		}
	}
	totalDuration := time.Since(runStart).Milliseconds()

	serverName := "本地 / 无需服务器"
	serverID := ""
	endpoint := ""
	if opts.Session != nil {
		serverName = opts.Session.Server.Name
		serverID = opts.Session.Server.ID
		endpoint = fmt.Sprintf("%s:%d/%s", opts.Session.Server.Host, opts.Session.Server.Port, opts.Session.Server.User)
	}

	wfSnapshot := wf
	record := HistoryItem{
		ID:               runID,
		Kind:             "workflow",
		WorkflowID:       wf.ID,
		WorkflowSnapshot: &wfSnapshot,
		Origin:           "工作流 / " + wf.Name,
		Server:           serverName,
		ServerID:         serverID,
		Endpoint:         endpoint,
		Time:             startedAt,
		Status:           status,
		Duration:         &totalDuration,
		Inputs:           resolvedInputs,
		Trace:            &trace,
		SkippedNodeIDs:   &skipped,
		FinalOutputs:     finalOutputs,
		Error:            runError,
	}

	emitEvent("run-end", map[string]any{
		"runId":          runID,
		"status":         status,
		"duration":       totalDuration,
		"skippedNodeIds": skipped,
		"finalOutputs":   finalOutputs,
		"error":          runError,
		"record":         record,
	})

	return record, nil
}

func (e *WorkflowEngine) GenerateWorkflowFromPrompt(request string) (map[string]any, error) {
	if e.deps.CallModel == nil {
		return nil, errors.New("模型服务不可用")
	}
	promptText := strings.TrimSpace(request)
	if promptText == "" {
		return nil, errors.New("请输入工作流需求描述")
	}
	sys := strings.Join([]string{
		"你是服务器运维工作流编排专家。根据用户描述生成类似 Dify 的可执行 SSH 运维工作流 JSON。只返回严格 JSON，不要包含 Markdown 说明。",
		GeneratedCleanupRules,
		`若关键操作目标完全无法推断，可返回 {"question":"需要补充的问题"}；只要目标明确或可通过开始参数传入，就直接生成完整工作流。`,
		"工作流 JSON 格式：",
		`{"name":"工作流名称","description":"简短说明","nodes":[{"id":"nodeId","type":"节点类型","data":{...}}],"edges":[{"source":"源节点id","sourceHandle":"出口桩","target":"目标节点id","targetHandle":"in"}]}`,
		"可用节点类型及 data 字段：",
		`1. start (必须有且仅1个，id="start"): {"title":"开始","variables":[{"key":"参数键","label":"中文名","type":"text|number|file|path|select","required":true,"defaultValue":""}]}`,
		`2. end (建议收尾): {"title":"结束","outputs":[{"key":"result","label":"结果","valueTemplate":"{{#上游节点id.字段#}}"}]}`,
		`3. classifier (意图识别): {"title":"意图识别","input":"{{#start.参数#}}","instruction":"判断规则","classes":[{"id":"c1","name":"分类1","description":"说明"}]} -> 对应 sourceHandle 为 "class_c1"`,
		`4. if_else (条件分支): {"title":"条件分支","branches":[{"id":"b1","label":"IF","logic":"and","conditions":[{"variable":"{{#cmd1.exitCode#}}","operator":"equals|not_equals|contains|not_contains|regex|gt|lt|empty|not_empty","value":"0"}]}]} -> 命中走 sourceHandle="b1"，兜底走 sourceHandle="else"`,
		`5. upload: {"title":"上传文件","source":"{{#start.localFile#}}","dest":"{{#start.targetDir#}}/{{#start.localFile:filename#}}","continueOnError":false}`,
		`6. move: {"title":"移动文件","source":"/绝对源路径","dest":"/绝对目标路径","continueOnError":false}`,
		`7. extract: {"title":"解压归档","source":"/绝对压缩包路径","dest":"/绝对目标目录","continueOnError":false}`,
		`8. tail: {"title":"查看日志","source":"/绝对日志路径","lines":100,"continueOnError":false}`,
		`9. command: {"title":"自定义命令","command":"单行或多行 shell 命令","cwd":"","timeoutSec":300,"continueOnError":false}`,
		`10. llm (AI分析): {"title":"AI 分析","systemPrompt":"系统角色","userPrompt":"分析以下输出：{{#tail1.output#}}","continueOnError":false}`,
		`11. delay: {"title":"延时等待","seconds":5}`,
		`12. approval: {"title":"人工确认","message":"即将执行关键操作，确认是否继续？"}`,
		`13. template: {"title":"文本模板","content":"组装内容 {{#llm1.text#}}"}`,
		`14. http: {"title":"HTTP 请求","method":"GET|POST","url":"https://...","headers":[],"bodyType":"none|json|text","body":"","timeoutSec":30,"continueOnError":false}`,
		`除 classifier 和 if_else 外，所有节点的 sourceHandle 必须为 "default"。`,
		"变量引用统一使用 {{#nodeId.field#}}；对 file 类型入参可用 {{#start.key:filename#}} 引用文件名。",
		"不能出现循环连线或自环；同一 (source, sourceHandle) 只能有 1 条出边。",
	}, "\n")

	raw, err := e.deps.CallModel([]ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: promptText},
	}, "")
	if err != nil {
		return nil, err
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(stripCodeFence(raw)), &parsed); err != nil || parsed == nil {
		return nil, errors.New("模型未返回有效的工作流 JSON，请重试")
	}
	if q := strings.TrimSpace(asString(parsed["question"])); q != "" {
		return map[string]any{"question": q}, nil
	}
	nodesRaw, ok := parsed["nodes"].([]any)
	if !ok || len(nodesRaw) == 0 {
		return nil, errors.New("模型返回的工作流结构无效")
	}
	for _, n := range nodesRaw {
		nm, _ := n.(map[string]any)
		if asString(nm["type"]) == "command" {
			data, _ := nm["data"].(map[string]any)
			cmd := asString(data["command"])
			if strings.TrimSpace(cmd) == "" || strings.ContainsRune(cmd, 0) {
				return nil, errors.New("模型生成的命令节点内容无效")
			}
			if HasRelativeDeleteGlob(cmd) {
				return nil, errors.New("生成的删除命令使用了相对通配符，请指定绝对目录后重新生成")
			}
		}
	}

	name := strings.TrimSpace(asString(parsed["name"]))
	if name == "" {
		name = "AI 生成工作流"
	}
	edgesRaw, _ := parsed["edges"].([]any)
	if edgesRaw == nil {
		edgesRaw = []any{}
	}
	wf, ok := MigrateLegacyTemplateMap(map[string]any{
		"id":          uuid.NewString(),
		"version":     2,
		"name":        name,
		"description": strings.TrimSpace(asString(parsed["description"])),
		"serverId":    "",
		"nodes":       nodesRaw,
		"edges":       edgesRaw,
	})
	if !ok {
		return nil, errors.New("模型返回的工作流结构无效")
	}
	if err := ValidateWorkflow(wf, nil); err != nil {
		return nil, err
	}
	return map[string]any{"workflow": wf}, nil
}

func (e *WorkflowEngine) GenerateCommandFromPrompt(req WorkflowCommandRequest) (map[string]any, error) {
	if e.deps.CallModel == nil {
		return nil, errors.New("模型服务不可用")
	}
	promptText := strings.TrimSpace(req.Request)
	if promptText == "" {
		return nil, errors.New("请输入想要让 AI 生成的命令需求")
	}
	sys := strings.Join([]string{
		"你是 Linux / SSH 运维 Shell 命令助手。根据用户在工作流「自定义命令」节点中的需求生成安全、可执行的 Shell 命令。只返回严格 JSON。",
		GeneratedCleanupRules,
		`返回格式：{"command":"Shell 命令（支持多行）","explanation":"简短中文说明"}；如果关键路径或目标完全不明确，返回 {"question":"需要补充的问题"}。`,
		"输入可能包含 workflowContext（完整画布节点与连线上下文，含开始节点文件/文本入参、上传文件 upload / 移动 move / 解压 extract / 命令 command 等节点的路径配置与输出 token）和 availableVariables（变量列表，relation 为 upstream=已连线上游、start=开始入参、canvas=画布中未连线节点）。",
		"如果传入了可用变量列表或 workflowContext（token 形如 {{#节点id.字段#}}），在需要引用前置节点输出或开始入参时直接使用对应 token。",
		"重要：当用户提到“刚上传的文件”“上传的压缩包”“前面步骤的文件/路径/输出”等，禁止反问用户具体文件名，必须直接结合 workflowContext 和 availableVariables 生成动态变量命令：",
		"1) 若已有连线上游 upload 节点（relation=\"upstream\"），优先使用 {{#<uploadId>.filename#}} 或 {{#<uploadId>.remotePath#}}；",
		"2) 若 upload 节点在画布中但尚未连线（relation=\"canvas\"），仍使用 {{#<uploadId>.filename#}} / {{#<uploadId>.remotePath#}}（或当上传源文件来自开始文件入参时可用 {{#start.<参数键>:filename#}}）生成命令，并在 explanation 中简短提醒用户将上传节点连线到当前命令节点之前；",
		"3) 清理目录内除指定/刚上传文件外的所有文件与子目录时，必须使用绝对目录和安全写法（禁止相对通配符），例如：find /目标目录 -mindepth 1 -maxdepth 1 ! -name '{{#<uploadId>.filename#}}' -exec rm -rf -- {} +。",
		"若用户提供了当前已有命令，可在此基础上修改、补充或优化。禁止返回包含控制字符（\\0）的命令。",
	}, "\n")

	userObj := map[string]any{"request": promptText}
	if req.CurrentCommand != "" {
		userObj["currentCommand"] = req.CurrentCommand
	}
	if req.Cwd != "" {
		userObj["cwd"] = req.Cwd
	}
	if len(req.Variables) > 0 {
		userObj["availableVariables"] = req.Variables
	}
	if req.WorkflowContext != nil {
		userObj["workflowContext"] = req.WorkflowContext
	}
	userBytes, _ := json.Marshal(userObj)

	raw, err := e.deps.CallModel([]ChatMessage{
		{Role: "system", Content: sys},
		{Role: "user", Content: string(userBytes)},
	}, "")
	if err != nil {
		return nil, err
	}
	var parsed struct {
		Question    string `json:"question"`
		Command     string `json:"command"`
		Explanation string `json:"explanation"`
	}
	if err := json.Unmarshal([]byte(stripCodeFence(raw)), &parsed); err != nil {
		return nil, errors.New("模型未返回有效的命令 JSON，请重试")
	}
	if q := strings.TrimSpace(parsed.Question); q != "" {
		return map[string]any{"question": q}, nil
	}
	cmd := strings.TrimSpace(strings.ReplaceAll(parsed.Command, "\r\n", "\n"))
	if cmd == "" || strings.ContainsRune(cmd, 0) {
		return nil, errors.New("模型没有生成有效的命令")
	}
	if HasRelativeDeleteGlob(cmd) {
		return nil, errors.New("生成的删除命令使用了相对通配符，请指定绝对目录后重新生成")
	}
	return map[string]any{
		"command":     cmd,
		"explanation": strings.TrimSpace(parsed.Explanation),
	}, nil
}
