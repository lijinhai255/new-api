package volcengine

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relay/constant"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestVolcengineASRUploadAndResponse(t *testing.T) {
	// A real one-second, mono PCM WAV, rather than trusting a client duration.
	wav := make([]byte, 44+16000)
	copy(wav, "RIFF")
	binary.LittleEndian.PutUint32(wav[4:], uint32(len(wav)-8))
	copy(wav[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(wav[16:], 16)
	binary.LittleEndian.PutUint16(wav[20:], 1)
	binary.LittleEndian.PutUint16(wav[22:], 1)
	binary.LittleEndian.PutUint32(wav[24:], 8000)
	binary.LittleEndian.PutUint32(wav[28:], 16000)
	binary.LittleEndian.PutUint16(wav[32:], 2)
	binary.LittleEndian.PutUint16(wav[34:], 16)
	copy(wav[36:], "data")
	binary.LittleEndian.PutUint32(wav[40:], 16000)
	requestBody := &bytes.Buffer{}
	form := multipart.NewWriter(requestBody)
	file, err := form.CreateFormFile("file", "speech.WAV")
	require.NoError(t, err)
	_, err = file.Write(wav)
	require.NoError(t, err)
	require.NoError(t, form.WriteField("show_utterances", "false"))
	require.NoError(t, form.Close())
	service.InitHttpClient()
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		assert.Equal(t, "/api/v3/auc/bigmodel/recognize/flash", r.URL.Path)
		assert.Equal(t, "fake-asr-key", r.Header.Get("X-Api-Key"))
		assert.Empty(t, r.Header.Get("Authorization"))
		assert.Equal(t, "volc.bigasr.auc_turbo", r.Header.Get("X-Api-Resource-Id"))
		var sent map[string]any
		require.NoError(t, common.DecodeJson(r.Body, &sent))
		audio := sent["audio"].(map[string]any)
		assert.Equal(t, base64.StdEncoding.EncodeToString(wav), audio["data"])
		assert.Nil(t, audio["url"], "direct uploads must not require public object storage")
		assert.Equal(t, false, sent["request"].(map[string]any)["show_utterances"])
		w.Header().Set("X-Api-Status-Code", "20000000")
		_, _ = io.WriteString(w, `{"audio_info":{"duration":1000},"result":{"text":"你好世界","utterances":[{"start_time":0,"end_time":1000,"text":"你好世界"}]}}`)
	}))
	defer upstream.Close()
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", requestBody)
	c.Request.Header.Set("Content-Type", form.FormDataContentType())
	info := &relaycommon.RelayInfo{ChannelMeta: &relaycommon.ChannelMeta{ApiKey: "fake-asr-key", ChannelBaseUrl: upstream.URL, UpstreamModelName: "volc.bigasr.auc_turbo"}, RelayMode: constant.RelayModeAudioTranscription, Request: &dto.AudioRequest{ResponseFormat: "verbose_json"}}
	a := &Adaptor{}
	reader, err := a.ConvertAudioRequest(c, info, dto.AudioRequest{Model: "volc.bigasr.auc_turbo", ResponseFormat: "verbose_json"})
	require.NoError(t, err)
	response, err := a.DoRequest(c, info, reader)
	require.NoError(t, err)
	usage, apiErr := a.DoResponse(c, response.(*http.Response), info)
	require.Nil(t, apiErr)
	var result map[string]any
	require.NoError(t, common.Unmarshal(w.Body.Bytes(), &result))
	assert.Equal(t, "你好世界", result["text"])
	assert.Equal(t, common.QuotaRound(1000.0/60), usage.(*dto.Usage).PromptTokens, "preserve the existing audio-minute billing scale")
}

func TestVolcengineASRRejectsUntrustedDuration(t *testing.T) {
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	info := &relaycommon.RelayInfo{RelayMode: constant.RelayModeAudioTranscription}
	response := &http.Response{StatusCode: 200, Header: http.Header{"X-Api-Status-Code": []string{"20000000"}}, Body: io.NopCloser(strings.NewReader(`{"audio_info":{"duration":1e100},"result":{"text":"x"}}`))}
	_, err := (&Adaptor{}).DoResponse(c, response, info)
	require.NotNil(t, err)
	assert.Empty(t, w.Body.String())
}

func TestVolcengineASRClientValidationStatus(t *testing.T) {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/v1/audio/transcriptions", nil)
	info := &relaycommon.RelayInfo{RelayMode: constant.RelayModeAudioTranscription}
	_, err := (&Adaptor{}).ConvertAudioRequest(c, info, dto.AudioRequest{ResponseFormat: "xml"})
	require.Error(t, err)
	// AudioHelper wraps converter failures this way; the client status must survive.
	wrapped := types.NewError(err, types.ErrorCodeConvertRequestFailed, types.ErrOptionWithSkipRetry())
	assert.Equal(t, http.StatusBadRequest, wrapped.StatusCode)
}
