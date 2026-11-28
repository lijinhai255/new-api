package volcengine

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/dto"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/service"
	"github.com/gin-gonic/gin"
)

const (
	asrMaxBytes      = 20 * 1024 * 1024
	asrMaxSeconds    = 2 * 60 * 60
	asrFormatContext = "volcengine_asr_format"
	asrTokensContext = "volcengine_asr_tokens"
)

// The official flash API accepts audio.data directly. Unlike the async URL
// API, it needs no public object storage and performs no user-URL fetch here.
// https://docs.volcengine.com/docs/doubao-voice/large-model-recording-file-lite-recognition-api
func convertASRRequest(c *gin.Context, request dto.AudioRequest) (io.Reader, error) {
	format := request.ResponseFormat
	if format == "" {
		format = "json"
	}
	if format != "json" && format != "text" && format != "verbose_json" {
		return nil, errors.New("ASR response_format must be json, text or verbose_json")
	}
	form, err := common.ParseMultipartFormReusable(c)
	if err != nil {
		return nil, fmt.Errorf("parse ASR upload: %w", err)
	}
	defer form.RemoveAll()
	files := form.File["file"]
	if len(files) != 1 || files[0].Size < 1 || files[0].Size > asrMaxBytes {
		return nil, errors.New("ASR requires one audio file of at most 20 MiB")
	}
	ext := strings.ToLower(filepath.Ext(files[0].Filename))
	if ext != ".wav" && ext != ".mp3" && ext != ".ogg" && ext != ".opus" {
		return nil, errors.New("ASR accepts WAV, MP3 or OGG/Opus files")
	}
	file, err := files[0].Open()
	if err != nil {
		return nil, errors.New("cannot open ASR audio")
	}
	defer file.Close()
	duration, err := common.GetAudioDuration(c.Request.Context(), file, ext)
	if err != nil || math.IsNaN(duration) || math.IsInf(duration, 0) || duration <= 0 || duration > asrMaxSeconds {
		return nil, errors.New("ASR audio must be valid and no longer than two hours")
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return nil, errors.New("cannot read ASR audio")
	}
	data, err := io.ReadAll(io.LimitReader(file, asrMaxBytes+1))
	if err != nil || len(data) > asrMaxBytes {
		return nil, errors.New("ASR audio exceeds the upload limit")
	}
	options := map[string]any{"model_name": "bigmodel"}
	for _, key := range []string{"enable_itn", "enable_punc", "enable_ddc", "enable_speaker_info", "show_utterances"} {
		if values := form.Value[key]; len(values) > 0 {
			value, parseErr := strconv.ParseBool(values[0])
			if parseErr != nil {
				return nil, fmt.Errorf("%s must be a boolean", key)
			}
			options[key] = value
		}
	}
	// SSD selects speaker separation, not the ASR model version.
	if values := form.Value["ssd_version"]; len(values) > 0 {
		options["ssd_version"] = values[0]
	}
	audio := map[string]any{"data": base64.StdEncoding.EncodeToString(data)}
	if len(request.Language) > 0 {
		var language string
		if err := common.Unmarshal(request.Language, &language); err != nil {
			return nil, errors.New("language must be a string")
		}
		if language != "" {
			audio["language"] = language
		}
	}
	body, err := common.Marshal(map[string]any{"user": map[string]string{"uid": "new-api"}, "audio": audio, "request": options})
	if err != nil {
		return nil, err
	}
	c.Set(asrFormatContext, format)
	// Match CountRequestToken's existing audio-minute scale; never replace it
	// with seconds, which would undercharge existing administrator prices.
	c.Set(asrTokensContext, common.QuotaRound(math.Ceil(duration)/60*1000))
	return bytes.NewReader(body), nil
}

func setupASRHeaders(headers *http.Header, key string) error {
	headers.Del("Authorization")
	headers.Set("Content-Type", "application/json")
	headers.Set("X-Api-Resource-Id", "volc.bigasr.auc_turbo")
	headers.Set("X-Api-Request-Id", generateRequestID())
	headers.Set("X-Api-Sequence", "-1")
	parts := strings.Split(key, "|")
	if len(parts) == 1 && strings.TrimSpace(key) != "" {
		headers.Set("X-Api-Key", strings.TrimSpace(key))
		return nil
	}
	if len(parts) != 2 || strings.TrimSpace(parts[0]) == "" || strings.TrimSpace(parts[1]) == "" {
		return errors.New("ASR requires an API key or app_id|access_key")
	}
	headers.Set("X-Api-App-Key", strings.TrimSpace(parts[0]))
	headers.Set("X-Api-Access-Key", strings.TrimSpace(parts[1]))
	return nil
}

func handleASRResponse(c *gin.Context, response *http.Response, info *relaycommon.RelayInfo) (*dto.Usage, *types.NewAPIError) {
	badResponse := func() (*dto.Usage, *types.NewAPIError) {
		return nil, types.NewErrorWithStatusCode(errors.New("invalid ASR upstream response"), types.ErrorCodeBadResponse, http.StatusBadGateway)
	}
	if response == nil || response.Body == nil {
		return badResponse()
	}
	defer service.CloseResponseBodyGracefully(response)
	code := response.Header.Get("X-Api-Status-Code")
	if response.StatusCode != http.StatusOK || (code != "20000000" && code != "20000003") {
		return badResponse()
	}
	var result struct {
		AudioInfo struct {
			Duration float64 `json:"duration"`
		} `json:"audio_info"`
		Result struct {
			Text       string `json:"text"`
			Utterances []struct {
				Text  string  `json:"text"`
				Start float64 `json:"start_time"`
				End   float64 `json:"end_time"`
			} `json:"utterances"`
		} `json:"result"`
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, 8*1024*1024+1))
	if err != nil || len(data) > 8*1024*1024 || common.Unmarshal(data, &result) != nil {
		return badResponse()
	}
	duration := result.AudioInfo.Duration / 1000
	if math.IsNaN(duration) || math.IsInf(duration, 0) || duration < 0 || duration > asrMaxSeconds {
		return badResponse()
	}
	tokens := c.GetInt(asrTokensContext)
	if tokens == 0 {
		tokens = info.GetEstimatePromptTokens()
	}
	if duration > 0 {
		tokens = common.QuotaRound(math.Ceil(duration) / 60 * 1000)
	}
	if tokens < 1 {
		return badResponse()
	}
	switch c.GetString(asrFormatContext) {
	case "text":
		c.Data(http.StatusOK, "text/plain; charset=utf-8", []byte(result.Result.Text))
	case "verbose_json":
		segments := make([]dto.Segment, 0, len(result.Result.Utterances))
		for i, item := range result.Result.Utterances {
			if item.Start < 0 || item.End < item.Start || item.End > asrMaxSeconds*1000 {
				return badResponse()
			}
			segments = append(segments, dto.Segment{Id: i, Start: item.Start / 1000, End: item.End / 1000, Text: item.Text})
		}
		c.JSON(http.StatusOK, dto.WhisperVerboseJSONResponse{Task: "transcribe", Duration: duration, Text: result.Result.Text, Segments: segments})
	default:
		c.JSON(http.StatusOK, dto.AudioResponse{Text: result.Result.Text})
	}
	return &dto.Usage{PromptTokens: tokens, TotalTokens: tokens}, nil
}
