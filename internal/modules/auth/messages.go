package auth

import (
	"bytes"
	"encoding/json"
	"strconv"
	"unicode/utf8"
)

func (c ChannelConfig) message(summary string) any {
	switch c.Kind {
	case "wecom", "dingtalk":
		return map[string]any{"msgtype": "text", "text": map[string]string{"content": summary}}
	case "feishu":
		return map[string]any{"msg_type": "text", "content": map[string]string{"text": summary}}
	case "telegram":
		return map[string]string{"chat_id": c.Recipient, "text": summary}
	case "bark":
		return map[string]string{"device_key": c.Secret, "body": summary}
	default:
		return map[string]string{"text": summary}
	}
}

// 只认完整对象中的明确回执，避免重复字段覆盖拒绝结果或缺失字段被当成零值。
func receiptFields(body []byte) map[string]string {
	if !utf8.Valid(body) || !json.Valid(body) {
		return nil
	}
	d := json.NewDecoder(bytes.NewReader(body))
	if t, _ := d.Token(); t != json.Delim('{') {
		return nil
	}
	fields := map[string]string{}
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil
		}
		name := key.(string)
		var value json.RawMessage
		if _, exists := fields[name]; exists || d.Decode(&value) != nil {
			return nil
		}
		fields[name] = string(value)
	}
	return fields
}

func receipt(kind string, body []byte) string {
	fields := receiptFields(body)
	if fields == nil {
		return "unavailable"
	}
	field, want := "errcode", "0"
	switch kind {
	case "telegram":
		switch fields["ok"] {
		case "false":
			return "rejected"
		case "true":
			result := receiptFields([]byte(fields["result"]))
			id, err := strconv.ParseInt(result["message_id"], 10, 64)
			if err == nil && id > 0 && fields["error_code"] == "" {
				return ""
			}
		}
		return "unavailable"
	case "bark":
		field, want = "code", "200"
	case "feishu":
		field = "code"
		if legacy, ok := fields["StatusCode"]; ok && legacy != "0" {
			return "rejected"
		}
	case "dingtalk":
		if fields[field] == `"0"` {
			return ""
		}
	case "wecom":
	default:
		return "unavailable"
	}
	if fields[field] == want {
		return ""
	}
	if _, err := strconv.ParseInt(fields[field], 10, 64); err == nil {
		return "rejected"
	}
	return "unavailable"
}
