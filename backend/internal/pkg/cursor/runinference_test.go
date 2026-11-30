package cursor

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/require"
)

func decodePayload(t *testing.T, frame []byte) map[string]json.RawMessage {
	t.Helper()
	decoder := NewFrameDecoder()
	frames, err := decoder.Push(frame)
	require.NoError(t, err)
	require.Len(t, frames, 1)
	var out map[string]json.RawMessage
	require.NoError(t, json.Unmarshal(frames[0].Payload, &out))
	return out
}

func TestSessionRunRequestThenInvokeModel(t *testing.T) {
	session := NewSession()
	require.Equal(t, PhaseAwaitRunReady, session.Phase())

	runFrame, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "conv-1",
			"requestedModel": map[string]any{"modelId": "claude-fable-5", "builtInModel": true},
			"agentMode":      "agent",
		},
	})
	require.NoError(t, err)

	event, err := session.Handle(frameOf(runFrame))
	require.NoError(t, err)
	require.Equal(t, ClientEventRunRequest, event.Kind)
	require.Equal(t, "claude-fable-5", event.RunRequest.RequestedModel.ModelID)
	require.Equal(t, "conv-1", session.ConversationID())
	require.Equal(t, PhaseAwaitInvocation, session.Phase())

	invokeFrame, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{
			"invocationId": "inv-1",
			"request": map[string]any{
				"messages":    []map[string]any{{"role": RoleUser, "text": "hi"}},
				"modelConfig": map[string]any{"maxTokens": 1024},
			},
		},
	})
	require.NoError(t, err)

	event, err = session.Handle(frameOf(invokeFrame))
	require.NoError(t, err)
	require.Equal(t, ClientEventInvokeModel, event.Kind)
	require.Equal(t, "inv-1", session.InvocationID())
	require.Len(t, event.InvokeModel.Request.Messages, 1)
	require.Equal(t, RoleUser, event.InvokeModel.Request.Messages[0].Role)
	require.Equal(t, "hi", *event.InvokeModel.Request.Messages[0].Text)
	require.Equal(t, 1024, event.InvokeModel.Request.ModelConfig.MaxTokens)
}

func TestSessionRejectsInvokeModelBeforeRunReady(t *testing.T) {
	session := NewSession()
	frame, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "inv-1", "request": map[string]any{}},
	})
	require.NoError(t, err)

	_, err = session.Handle(frameOf(frame))
	require.Error(t, err)
	require.Contains(t, err.Error(), "before runReady")
}

func TestSessionRejectsRunRequestWithoutModel(t *testing.T) {
	session := NewSession()
	frame, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{"conversationId": "conv-1"},
	})
	require.NoError(t, err)

	_, err = session.Handle(frameOf(frame))
	require.Error(t, err)
	require.Contains(t, err.Error(), "requestedModel.modelId")
}

func TestSessionFinishRunRequiresInvocationEnd(t *testing.T) {
	session := awaitInvocation(t)

	finishFrame, err := EncodeJSONFrame(map[string]any{"finishRun": map[string]any{}})
	require.NoError(t, err)

	_, err = session.Handle(frameOf(finishFrame))
	require.Error(t, err, "finishRun must not be accepted while the invocation is live")
	require.Contains(t, err.Error(), "invocationEnd")

	session.MarkInvocationEnded()
	require.Equal(t, PhaseFinishing, session.Phase())

	event, err := session.Handle(frameOf(finishFrame))
	require.NoError(t, err)
	require.Equal(t, ClientEventFinishRun, event.Kind)
	require.Equal(t, PhaseEnded, session.Phase())
}

func TestSessionCancelThenFinish(t *testing.T) {
	session := awaitInvocation(t)

	cancelFrame, err := EncodeJSONFrame(map[string]any{
		"cancelInvocation": map[string]any{"invocationId": "inv-1"},
	})
	require.NoError(t, err)

	event, err := session.Handle(frameOf(cancelFrame))
	require.NoError(t, err)
	require.Equal(t, ClientEventCancelInvocation, event.Kind)
	require.Equal(t, "inv-1", event.Cancel.InvocationID)
	require.Equal(t, PhaseFinishing, session.Phase())

	finishFrame, err := EncodeJSONFrame(map[string]any{"finishRun": map[string]any{}})
	require.NoError(t, err)
	_, err = session.Handle(frameOf(finishFrame))
	require.NoError(t, err)
}

func TestSessionDropsControlFrames(t *testing.T) {
	session := NewSession()
	frame := Frame{Flags: FlagControl, Payload: []byte("not-json")}
	event, err := session.Handle(frame)
	require.NoError(t, err)
	require.Nil(t, event)
	require.Equal(t, PhaseAwaitRunReady, session.Phase())
}

func TestServerEncoders(t *testing.T) {
	ready, err := EncodeRunReady("claude-fable-5")
	require.NoError(t, err)
	envelope := decodePayload(t, ready)
	var runReady struct {
		ResolvedModel struct {
			ModelID string `json:"modelId"`
		} `json:"resolvedModel"`
	}
	require.NoError(t, json.Unmarshal(envelope["runReady"], &runReady))
	require.Equal(t, "claude-fable-5", runReady.ResolvedModel.ModelID)

	text, err := EncodeInvocationResponseFrame("inv-1", Response{
		TextPart: &TextDelta{Text: "hello"},
	})
	require.NoError(t, err)
	envelope = decodePayload(t, text)
	var response struct {
		InvocationID string `json:"invocationId"`
		Response     struct {
			TextPart struct {
				Text string `json:"text"`
			} `json:"textPart"`
		} `json:"response"`
	}
	require.NoError(t, json.Unmarshal(envelope["invocationResponse"], &response))
	require.Equal(t, "inv-1", response.InvocationID)
	require.Equal(t, "hello", response.Response.TextPart.Text)

	end, err := EncodeInvocationEndFrame("inv-1", nil)
	require.NoError(t, err)
	envelope = decodePayload(t, end)
	require.Contains(t, string(envelope["invocationEnd"]), "inv-1")
	require.NotContains(t, string(envelope["invocationEnd"]), "error")
}

func TestEncodeEndStreamFrame(t *testing.T) {
	clean, err := EncodeEndStreamFrame(nil)
	require.NoError(t, err)
	frames := mustDecodeOne(t, clean)
	require.True(t, frames.IsEnd())
	require.Empty(t, frames.Payload)

	withError, err := EncodeEndStreamFrame(&Status{Code: 8, Message: "rate limited"})
	require.NoError(t, err)
	frames = mustDecodeOne(t, withError)
	require.True(t, frames.IsEnd())
	parsed, parseErr := ParseConnectError(frames.Payload)
	require.NoError(t, parseErr)
	require.Equal(t, 429, parsed.Status)
}

func TestStatusHTTPStatus(t *testing.T) {
	require.Equal(t, 200, (*Status)(nil).HTTPStatus())
	cases := map[int]int{1: 499, 3: 400, 4: 504, 5: 404, 7: 403, 8: 429, 9: 400, 12: 501, 14: 503, 16: 401, 2: 502}
	for code, want := range cases {
		require.Equal(t, want, (&Status{Code: code}).HTTPStatus(), "grpc code %d", code)
	}
}

func frameOf(encoded []byte) Frame {
	decoder := NewFrameDecoder()
	frames, err := decoder.Push(encoded)
	if err != nil || len(frames) != 1 {
		panic("frameOf: expected exactly one frame")
	}
	return frames[0]
}

func mustDecodeOne(t *testing.T, encoded []byte) Frame {
	t.Helper()
	return frameOf(encoded)
}

func awaitInvocation(t *testing.T) *Session {
	t.Helper()
	session := NewSession()
	run, err := EncodeJSONFrame(map[string]any{
		"runRequest": map[string]any{
			"conversationId": "conv-1",
			"requestedModel": map[string]any{"modelId": "claude-fable-5"},
		},
	})
	require.NoError(t, err)
	_, err = session.Handle(frameOf(run))
	require.NoError(t, err)

	invoke, err := EncodeJSONFrame(map[string]any{
		"invokeModel": map[string]any{"invocationId": "inv-1", "request": map[string]any{}},
	})
	require.NoError(t, err)
	_, err = session.Handle(frameOf(invoke))
	require.NoError(t, err)
	return session
}
