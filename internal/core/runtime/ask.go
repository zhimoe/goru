package runtime

import (
	"fmt"
	"strings"

	"github.com/zhimoe/mote/internal/protocol"
)

func parseAskToolArgs(args map[string]any) (protocol.AskRequest, bool, error) {
	if rawList, ok := args["questions"].([]any); ok && len(rawList) > 0 {
		questions := make([]protocol.AskQuestion, 0, len(rawList))
		for i, item := range rawList {
			m, ok := item.(map[string]any)
			if !ok {
				return protocol.AskRequest{}, false, fmt.Errorf("questions[%d] must be an object", i)
			}
			qText, _ := m["question"].(string)
			qText = strings.TrimSpace(qText)
			if qText == "" {
				return protocol.AskRequest{}, false, fmt.Errorf("questions[%d].question is required", i)
			}
			id, _ := m["id"].(string)
			id = strings.TrimSpace(id)
			if id == "" {
				id = fmt.Sprintf("q%d", i+1)
			}
			header, _ := m["header"].(string)
			multiple, _ := m["multiple"].(bool)
			allowOther := true
			if v, exists := m["allow_other"]; exists {
				if b, ok := v.(bool); ok {
					allowOther = b
				}
			}
			var opts []protocol.AskOption
			if rawOpts, ok := m["options"].([]any); ok {
				for _, opt := range rawOpts {
					switch v := opt.(type) {
					case string:
						if strings.TrimSpace(v) != "" {
							opts = append(opts, protocol.AskOption{Label: v})
						}
					case map[string]any:
						label, _ := v["label"].(string)
						desc, _ := v["description"].(string)
						if strings.TrimSpace(label) != "" {
							opts = append(opts, protocol.AskOption{Label: label, Description: desc})
						}
					}
				}
			}
			questions = append(questions, protocol.AskQuestion{
				ID:         id,
				Header:     strings.TrimSpace(header),
				Question:   qText,
				Options:    opts,
				Multiple:   multiple,
				AllowOther: allowOther,
			})
		}
		first := questions[0]
		flatOpts := make([]string, 0, len(first.Options))
		for _, opt := range first.Options {
			flatOpts = append(flatOpts, opt.Label)
		}
		return protocol.AskRequest{
			Question:   first.Question,
			Options:    flatOpts,
			Multiple:   first.Multiple,
			AllowOther: first.AllowOther,
			Questions:  questions,
		}, true, nil
	}

	q, _ := args["question"].(string)
	q = strings.TrimSpace(q)
	if q == "" {
		return protocol.AskRequest{}, false, fmt.Errorf("question or questions is required")
	}
	multiple, _ := args["multiple"].(bool)
	allowOther := true
	if v, exists := args["allow_other"]; exists {
		if b, ok := v.(bool); ok {
			allowOther = b
		}
	}
	var opts []string
	var askOpts []protocol.AskOption
	if raw, ok := args["options"].([]any); ok {
		for _, item := range raw {
			switch v := item.(type) {
			case string:
				opts = append(opts, v)
				askOpts = append(askOpts, protocol.AskOption{Label: v})
			case map[string]any:
				label, _ := v["label"].(string)
				desc, _ := v["description"].(string)
				if strings.TrimSpace(label) != "" {
					opts = append(opts, label)
					askOpts = append(askOpts, protocol.AskOption{Label: label, Description: desc})
				}
			}
		}
	}
	return protocol.AskRequest{
		Question:   q,
		Options:    opts,
		Multiple:   multiple,
		AllowOther: allowOther,
		Questions: []protocol.AskQuestion{{
			ID:         "q1",
			Question:   q,
			Options:    askOpts,
			Multiple:   multiple,
			AllowOther: allowOther,
		}},
	}, false, nil
}

func formatAskToolResponse(resp protocol.AskResponse, structured bool) string {
	if resp.Cancelled {
		if structured {
			return protocol.MarshalJSONString(map[string]any{"cancelled": true})
		}
		return "User cancelled the question."
	}
	if len(resp.Answers) > 0 {
		if structured || len(resp.Answers) > 1 {
			return protocol.MarshalJSONString(map[string]any{"cancelled": false, "answers": resp.Answers})
		}
		a := resp.Answers[0]
		if a.Cancelled {
			return "User cancelled the question."
		}
		parts := append([]string(nil), a.Selected...)
		if strings.TrimSpace(a.CustomText) != "" {
			parts = append(parts, strings.TrimSpace(a.CustomText))
		}
		if len(parts) > 0 {
			return strings.Join(parts, ", ")
		}
	}
	return resp.Answer
}
