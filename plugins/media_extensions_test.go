package plugins_test

import (
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/pkg/jsplugin"
	builtinplugins "github.com/QuantumNous/new-api/plugins"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func mediaExtensionPlugin(t *testing.T, key string) *jsplugin.LoadedPlugin {
	t.Helper()
	source, err := builtinplugins.Source(key)
	require.NoError(t, err)
	plugin, err := jsplugin.NewRegistry().RegisterFactory(source, jsplugin.Options{Key: key})
	require.NoError(t, err)
	return plugin
}

func TestMediaExtensionsKlingReferences(t *testing.T) {
	p := mediaExtensionPlugin(t, "kling")
	input := map[string]any{"model": "kling-v3", "prompt": "camera orbit", "images": []any{"https://cdn.example/a.png", "https://cdn.example/b.png", "https://cdn.example/c.png"}, "seconds": 5, "metadata": map[string]any{"sound": "on", "watermark_info": map[string]any{"enabled": false}}}
	value, err := p.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{"model": "kling-v3", "body": map[string]any{"kind": "json", "value": input}})
	require.NoError(t, err)
	intent := alibabaObject(t, value)
	driver := map[string]any{"model": "kling-v3", "upstreamModel": "kling-v3", "action": intent["action"], "requestBody": intent["requestBody"], "baseUrl": "https://kling.example", "apiKey": "ak|secret"}
	value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, driver)
	require.NoError(t, err)
	descriptor := alibabaObject(t, value)
	assert.Equal(t, "https://kling.example/v1/videos/multi-image2video", descriptor["url"])
	body := alibabaObject(t, descriptor["body"])
	assert.Len(t, body["image_list"], 3)
	assert.Equal(t, "on", body["sound"])
	assert.Equal(t, false, alibabaObject(t, body["watermark_info"])["enabled"])
}

func TestMediaExtensionsKlingOmniMappedAlias(t *testing.T) {
	p := mediaExtensionPlugin(t, "kling")
	for _, count := range []int{0, 1, 2, 3} {
		refs := []any{"https://cdn.example/a.png", "https://cdn.example/b.png", "https://cdn.example/c.png"}[:count]
		value, err := p.Engine.CallPath(t.Context(), "protocols", []string{"openai_responses", "decodeRequest"}, map[string]any{"model": "portrait", "body": map[string]any{"kind": "json", "value": map[string]any{"model": "portrait", "prompt": "a portrait", "images": refs}}})
		require.NoError(t, err)
		intent := alibabaObject(t, value)
		value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, map[string]any{"model": "portrait", "upstreamModel": "kling-v3-omni", "requestBody": intent["requestBody"], "action": intent["action"], "baseUrl": "https://vendor.example", "apiKey": "ak|secret"})
		require.NoError(t, err, "reference count %d", count)
		descriptor := alibabaObject(t, value)
		assert.Equal(t, "https://vendor.example/v1/videos/omni-video", descriptor["url"])
		body := alibabaObject(t, descriptor["body"])
		if count == 0 {
			assert.Nil(t, body["image_list"])
		} else {
			encoded, err := common.Marshal(body["image_list"])
			require.NoError(t, err)
			var list []map[string]any
			require.NoError(t, common.Unmarshal(encoded, &list))
			require.Len(t, list, count)
			assert.Equal(t, refs[0], list[0]["image_url"])
		}
	}
	value, err := p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, map[string]any{"model": "kling-v3-omni", "upstreamModel": "kling-v3-omni", "action": "reference_to_video", "requestBody": map[string]any{"model": "kling-v3-omni", "vendorBody": map[string]any{"model_name": "kling-v3-omni", "prompt": "a landscape"}}, "baseUrl": "https://vendor.example", "apiKey": "ak|secret"})
	require.NoError(t, err, "native Omni accepts text-only input")
	assert.Equal(t, "https://vendor.example/v1/videos/omni-video", alibabaObject(t, value)["url"])
}

func TestMediaExtensionsViduMultiframe(t *testing.T) {
	p := mediaExtensionPlugin(t, "vidu")
	input := map[string]any{"model": "viduq2-turbo", "start_image": "https://cdn.example/a.png", "duration": 1, "watermark": false, "image_settings": []any{map[string]any{"key_image": "https://cdn.example/b.png", "duration": 7}, map[string]any{"key_image": "https://cdn.example/c.png"}}}
	value, err := p.Engine.CallPath(t.Context(), "native", []string{"createTask"}, map[string]any{"path": "/ent/v2/multiframe", "body": map[string]any{"kind": "json", "value": input}})
	require.NoError(t, err)
	intent := alibabaObject(t, value)
	driver := map[string]any{"model": "viduq2-turbo", "upstreamModel": "viduq2-turbo", "action": intent["action"], "requestBody": intent["requestBody"], "baseUrl": "https://vidu.example", "apiKey": "key"}
	value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, driver)
	require.NoError(t, err)
	descriptor := alibabaObject(t, value)
	assert.Equal(t, "https://vidu.example/ent/v2/multiframe", descriptor["url"])
	assert.Equal(t, false, alibabaObject(t, descriptor["body"])["watermark"])
	value, err = p.Engine.CallPath(t.Context(), "extractUsage", nil, driver)
	require.NoError(t, err)
	assert.EqualValues(t, 12, alibabaObject(t, value)["duration"])
	for _, invalid := range []any{-1, 0, 8, 2.5, "bad"} {
		input["image_settings"] = []any{map[string]any{"key_image": "https://cdn.example/b.png", "duration": invalid}}
		value, err = p.Engine.CallPath(t.Context(), "native", []string{"createTask"}, map[string]any{"path": "/ent/v2/multiframe", "body": map[string]any{"kind": "json", "value": input}})
		if err == nil {
			driver["requestBody"] = alibabaObject(t, value)["requestBody"]
			_, err = p.Engine.CallPath(t.Context(), "extractUsage", nil, driver)
		}
		assert.Error(t, err, "segment duration %v must fail before billing", invalid)
	}
}

func TestMediaExtensionsHostProtocolRouting(t *testing.T) {
	for _, tc := range []struct {
		key, model, url string
		body            map[string]any
	}{
		{"kling", "kling-v1-6", "https://vendor.example/v1/videos/multi-image2video", map[string]any{"images": []any{"https://cdn.example/a.png", "https://cdn.example/b.png", "https://cdn.example/c.png"}}},
		{"kling", "kling-v3-omni", "https://vendor.example/v1/videos/omni-video", map[string]any{"metadata": map[string]any{"image_list": []any{map[string]any{"image_url": "https://cdn.example/a.png"}}}}},
		{"vidu", "viduq2-turbo", "https://vendor.example/ent/v2/multiframe", map[string]any{"metadata": map[string]any{"start_image": "https://cdn.example/a.png", "image_settings": []any{map[string]any{"key_image": "https://cdn.example/b.png", "duration": 7}, map[string]any{"key_image": "https://cdn.example/c.png", "duration": 5}}}}},
	} {
		t.Run(tc.key+tc.model, func(t *testing.T) {
			p := mediaExtensionPlugin(t, tc.key)
			tc.body["model"] = tc.model
			value, err := p.Engine.CallPath(t.Context(), "protocols", []string{"openai_video", "decodeRequest"}, map[string]any{"model": tc.model, "body": map[string]any{"kind": "json", "value": tc.body}})
			require.NoError(t, err)
			intent := alibabaObject(t, value)
			request := alibabaObject(t, intent["requestBody"])
			if tc.key == "vidu" {
				assert.EqualValues(t, 12, request["duration"])
			}
			value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, map[string]any{"model": tc.model, "upstreamModel": tc.model, "action": intent["action"], "requestBody": request, "baseUrl": "https://vendor.example", "apiKey": "ak|secret"})
			require.NoError(t, err)
			assert.Equal(t, tc.url, alibabaObject(t, value)["url"])
		})
	}
}

func TestMediaExtensionsViduImages(t *testing.T) {
	p := mediaExtensionPlugin(t, "vidu-image")
	value, err := p.Engine.CallPath(t.Context(), "protocols", []string{"openai_image", "decodeRequest"}, map[string]any{"model": "viduq2", "operation": "generate", "body": map[string]any{"kind": "json", "value": map[string]any{"model": "viduq2", "prompt": "a quiet forest", "n": 1}}})
	require.NoError(t, err)
	driver := map[string]any{"model": "viduq2", "upstreamModel": "viduq2", "requestBody": alibabaObject(t, value)["requestBody"], "baseUrl": "https://vidu.example", "apiKey": "key"}
	value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, driver)
	require.NoError(t, err)
	assert.Equal(t, "https://vidu.example/ent/v2/reference2image", alibabaObject(t, value)["url"])
	value, err = p.Engine.CallPath(t.Context(), "protocols", []string{"openai_image", "render"}, map[string]any{}, map[string]any{"data": map[string]any{"creations": []any{map[string]any{"url": "https://cdn.example/out.png"}}}})
	require.NoError(t, err)
	assert.Len(t, alibabaObject(t, value)["data"], 1)
	value, err = p.Engine.CallPath(t.Context(), "native", []string{"taskStatus"}, map[string]any{}, map[string]any{"task_id": "task_public", "status": "SUBMITTED", "data": map[string]any{"task_id": "vendor-private-id", "state": "created"}})
	require.NoError(t, err)
	query := alibabaObject(t, value)
	assert.Equal(t, "task_public", query["id"])
	assert.Nil(t, query["task_id"])
}

func TestMediaExtensionsOmniHuman(t *testing.T) {
	p := mediaExtensionPlugin(t, "jimeng-omnihuman")
	const model = "jimeng_realman_avatar_picture_omni_v15"
	value, err := p.Engine.CallPath(t.Context(), "native", []string{"createTask"}, map[string]any{"body": map[string]any{"kind": "json", "value": map[string]any{"model": model, "image_url": "https://cdn.example/person.png", "audio_url": "https://cdn.example/speech.mp3"}}})
	require.NoError(t, err)
	driver := map[string]any{"model": model, "upstreamModel": model, "requestBody": alibabaObject(t, value)["requestBody"], "baseUrl": "https://visual.volcengineapi.com", "apiKey": "ak|secret"}
	value, err = p.Engine.CallPath(t.Context(), "buildSubmitRequest", nil, driver)
	require.NoError(t, err)
	descriptor := alibabaObject(t, value)
	assert.Equal(t, "https://visual.volcengineapi.com/?Action=CVSubmitTask&Version=2022-08-31", descriptor["url"])
	var sent map[string]any
	require.NoError(t, common.Unmarshal([]byte(descriptor["body"].(string)), &sent))
	assert.Equal(t, model, sent["req_key"])
	value, err = p.Engine.CallPath(t.Context(), "parseTaskResult", nil, map[string]any{}, map[string]any{"code": 10000, "data": map[string]any{"status": "done", "video_url": "https://cdn.example/person.mp4"}})
	require.NoError(t, err)
	assert.Equal(t, "SUCCESS", alibabaObject(t, value)["status"])
}

func TestMediaExtensionsSeed3DArtifacts(t *testing.T) {
	p := mediaExtensionPlugin(t, "seed3d")
	body := map[string]any{"status": "succeeded", "content": map[string]any{"file_url": "https://cdn.example/model.zip"}}
	value, err := p.Engine.CallPath(t.Context(), "parseTaskResult", nil, map[string]any{}, body)
	require.NoError(t, err)
	assert.Equal(t, "https://cdn.example/model.zip", alibabaObject(t, value)["url"])
	value, err = p.Engine.CallPath(t.Context(), "listArtifacts", nil, map[string]any{"status": "SUCCESS", "data": body})
	require.NoError(t, err)
	var artifacts []map[string]any
	encoded, err := common.Marshal(value)
	require.NoError(t, err)
	require.NoError(t, common.Unmarshal(encoded, &artifacts))
	require.Len(t, artifacts, 1)
	assert.Equal(t, "file", artifacts[0]["type"], "a 3D archive must not be exposed as video")
	value, err = p.Engine.CallPath(t.Context(), "buildContentRequest", nil, map[string]any{"artifactKey": "file", "data": body, "clientRequest": map[string]any{"method": "GET"}})
	require.NoError(t, err)
	request := alibabaObject(t, value)
	assert.Equal(t, true, request["credentialless"])
	assert.Nil(t, request["headers"])
}
