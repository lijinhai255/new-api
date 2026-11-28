package controller

import (
	taskdto "github.com/QuantumNous/new-api/dto"
	"github.com/QuantumNous/new-api/i18n"
	"github.com/QuantumNous/new-api/middleware"
	"github.com/QuantumNous/new-api/relay"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/alicebob/miniredis/v2"
	"github.com/gin-gonic/gin"
	"github.com/go-redis/redis/v8"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/constant"
	"github.com/QuantumNous/new-api/model"
	"github.com/QuantumNous/new-api/setting/ratio_setting"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func setupProjectPolicyTest(t *testing.T) *model.User {
	t.Helper()
	db := modelManagementDB(t, "sqlite", "")
	configureTokenAutoGroupsTest(t, "5", `["default","vip"]`)
	user := &model.User{Username: "policy-owner", Password: "fixture", Group: "default", Status: common.UserStatusEnabled}
	require.NoError(t, db.Create(user).Error)
	require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))
	price := ratio_setting.ModelPrice2JSONString()
	t.Cleanup(func() { require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(price)) })
	require.NoError(t, ratio_setting.UpdateModelPriceByJSONString(`{"project-primary":1,"project-secondary":2,"project-other":3,"project-disabled":4}`))
	for index, fixture := range []struct {
		name, group string
		enabled     bool
	}{
		{"project-primary", "default", true},
		{"project-secondary", "default", true},
		{"project-other", "vip", true},
		{"project-disabled", "default", false},
		{"project-unpriced", "default", true},
	} {
		channel := &model.Channel{Id: index + 1, Name: fixture.name, Key: "fixture", Status: common.ChannelStatusEnabled}
		require.NoError(t, model.DB.Create(channel).Error)
		require.NoError(t, model.DB.Create(&model.Ability{Group: fixture.group, Model: fixture.name, ChannelId: channel.Id, Enabled: fixture.enabled}).Error)
	}
	return user
}

func projectPolicyTokenRequest() map[string]any {
	return map[string]any{
		"name": "Visual project", "group": "default", "expired_time": -1, "unlimited_quota": true,
		"default_model":        "project-primary",
		"model_limits_enabled": true, "model_limits": "project-primary,project-secondary,project-disabled,project-other,project-unpriced",
	}
}

func TestProjectPolicyManagementRoundTripAndOmission(t *testing.T) {
	user := setupProjectPolicyTest(t)
	request := projectPolicyTokenRequest()
	ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", request, user.Id)
	AddToken(ctx)
	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	var token model.Token
	require.NoError(t, model.DB.First(&token).Error)
	request["id"] = token.Id
	foreign, foreignRecorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", request, user.Id+1)
	UpdateToken(foreign)
	assert.False(t, decodeAPIResponse(t, foreignRecorder).Success)
	request["name"] = "Renamed project"
	delete(request, "default_model")
	ctx, recorder = newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", request, user.Id)
	UpdateToken(ctx)
	response = decodeAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	var data map[string]any
	require.NoError(t, common.Unmarshal(response.Data, &data))
	assert.Equal(t, "project-primary", data["default_model"])
	assert.NotContains(t, recorder.Body.String(), token.Key)

	request["default_model"] = ""
	ctx, recorder = newTokenAutoGroupsAuthenticatedContext(t, http.MethodPut, "/api/token/", request, user.Id)
	UpdateToken(ctx)
	response = decodeAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	require.NoError(t, common.Unmarshal(response.Data, &data))
	assert.Equal(t, "", data["default_model"])
}

func TestProjectPolicyRejectsUnavailableOrInvalidChoices(t *testing.T) {
	user := setupProjectPolicyTest(t)
	for _, fixture := range []struct {
		name      string
		overrides map[string]any
	}{
		{"outside whitelist", map[string]any{"model_limits": "project-secondary"}},
		{"other group", map[string]any{"default_model": "project-other"}},
		{"disabled", map[string]any{"default_model": "project-disabled"}},
		{"unpriced", map[string]any{"default_model": "project-unpriced"}},
	} {
		t.Run(fixture.name, func(t *testing.T) {
			request := projectPolicyTokenRequest()
			for key, value := range fixture.overrides {
				request[key] = value
			}
			ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodPost, "/api/token/", request, user.Id)
			AddToken(ctx)
			assert.False(t, decodeAPIResponse(t, recorder).Success)
		})
	}
}

func TestProjectPolicyListUsesLatestConsumeForOwnerAndToken(t *testing.T) {
	user := setupProjectPolicyTest(t)
	first := seedToken(t, model.DB, user.Id, "first", "fixture-first")
	second := seedToken(t, model.DB, user.Id, "second", "fixture-second")
	seedToken(t, model.DB, user.Id+1, "another owner", "fixture-third")
	require.NoError(t, model.LOG_DB.Create(&[]model.Log{
		{UserId: user.Id, TokenId: first.Id, Type: model.LogTypeConsume, ModelName: "older", CreatedAt: 10},
		{UserId: user.Id, TokenId: first.Id, Type: model.LogTypeConsume, ModelName: "newest", CreatedAt: 30},
		{UserId: user.Id, TokenId: first.Id, Type: model.LogTypeConsume, ModelName: "out-of-order", CreatedAt: 20},
		{UserId: user.Id + 1, TokenId: first.Id, Type: model.LogTypeConsume, ModelName: "foreign", CreatedAt: 40},
		{UserId: user.Id, TokenId: first.Id, Type: model.LogTypeError, ModelName: "failed", CreatedAt: 50},
	}).Error)
	ctx, recorder := newTokenAutoGroupsAuthenticatedContext(t, http.MethodGet, "/api/token/", nil, user.Id)
	common.SetContextKey(ctx, constant.ContextKeyUserGroup, "default")
	GetAllTokens(ctx)
	response := decodeAPIResponse(t, recorder)
	require.True(t, response.Success, response.Message)
	var data struct {
		Items []struct {
			ID    int    `json:"id"`
			Model string `json:"last_used_model"`
			Time  int64  `json:"last_model_used_at"`
		}
	}
	require.NoError(t, common.Unmarshal(response.Data, &data))
	require.Len(t, data.Items, 2)
	assert.Equal(t, second.Id, data.Items[0].ID)
	assert.Empty(t, data.Items[0].Model)
	assert.Equal(t, first.Id, data.Items[1].ID)
	assert.Equal(t, "newest", data.Items[1].Model)
	assert.EqualValues(t, 30, data.Items[1].Time)
}

func TestProjectPolicyAuthenticationAndReadOnly(t *testing.T) {
	user := setupProjectPolicyTest(t)
	require.NoError(t, i18n.Init())
	token := seedToken(t, model.DB, user.Id, "Project", "policyfixture")
	token.DefaultModel = "project-primary"
	token.ExpiredTime = -1
	token.UnlimitedQuota = true
	require.NoError(t, token.UpdateWithDefaultModel(true))
	router := gin.New()
	router.GET("/v1/project-policy", middleware.ProjectTokenAuth(), GetProjectPolicy)
	request := func(auth string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/v1/project-policy", nil)
		req.Header.Set("Authorization", auth)
		router.ServeHTTP(recorder, req)
		assert.Equal(t, "no-store", recorder.Header().Get("Cache-Control"))
		return recorder
	}
	for _, auth := range []string{"", "Bearer unknown", "Basic policyfixture", "Bearer policyfixture-extra"} {
		assert.Equal(t, http.StatusUnauthorized, request(auth).Code)
	}
	valid := request("Bearer sk-policyfixture")
	require.Equal(t, http.StatusOK, valid.Code, valid.Body.String())
	var policy projectPolicy
	require.NoError(t, common.Unmarshal(valid.Body.Bytes(), &policy))
	assert.Equal(t, "project-primary", policy.DefaultModel)
	assert.Equal(t, []string{"project-primary", "project-secondary"}, policy.AllowedModels)
	assert.Len(t, policy.Revision, 64)
	assert.NotContains(t, valid.Body.String(), token.Key)
	original := token.AccessedTime
	var stored model.Token
	require.NoError(t, model.DB.First(&stored, token.Id).Error)
	assert.Equal(t, original, stored.AccessedTime)
	token.Status = common.TokenStatusDisabled
	require.NoError(t, token.Update())
	assert.Equal(t, http.StatusUnauthorized, request("Bearer policyfixture").Code)
	token.Status = common.TokenStatusEnabled
	token.ExpiredTime = 1
	require.NoError(t, token.Update())
	assert.Equal(t, http.StatusUnauthorized, request("Bearer policyfixture").Code)
	require.NoError(t, model.DB.First(&stored, token.Id).Error)
	assert.Equal(t, common.TokenStatusEnabled, stored.Status)
	token.ExpiredTime = -1
	token.AllowIps = new("198.51.100.0/24")
	require.NoError(t, token.Update())
	assert.Equal(t, http.StatusForbidden, request("Bearer policyfixture").Code)
	token.AllowIps = nil
	require.NoError(t, token.Update())
	require.NoError(t, model.DB.Model(user).Update("status", common.UserStatusDisabled).Error)
	assert.Equal(t, http.StatusForbidden, request("Bearer policyfixture").Code)
}

func TestProjectPolicyDefaultCacheRefresh(t *testing.T) {
	user := setupProjectPolicyTest(t)
	server := miniredis.RunT(t)
	previous := common.RDB
	common.RDB = redis.NewClient(&redis.Options{Addr: server.Addr()})
	common.RedisEnabled = true
	t.Cleanup(func() { common.RDB.Close(); common.RDB = previous; common.RedisEnabled = false })
	token := seedToken(t, model.DB, user.Id, "cache", "cachefixture")
	token.DefaultModel = "project-primary"
	require.NoError(t, token.UpdateWithDefaultModel(true))
	server.FastForward(11 * time.Second)
	loaded, err := model.GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, "project-primary", loaded.DefaultModel)
	token.DefaultModel = "project-secondary"
	require.NoError(t, token.UpdateWithDefaultModel(true))
	loaded, err = model.GetTokenByKey(token.Key, false)
	require.NoError(t, err)
	assert.Equal(t, "project-secondary", loaded.DefaultModel)
}

func TestProjectPolicyDatabaseMatrix(t *testing.T) {
	for _, dialect := range []struct{ kind, env string }{{"sqlite", ""}, {"mysql", "TEST_MYSQL_DSN"}, {"postgres", "TEST_POSTGRES_DSN"}} {
		t.Run(dialect.kind, func(t *testing.T) {
			dsn := os.Getenv(dialect.env)
			if dialect.env != "" && dsn == "" {
				t.Skip("database DSN not configured")
			}
			db := modelManagementDB(t, dialect.kind, dsn)
			require.NoError(t, db.AutoMigrate(&model.Token{}, &model.Log{}))
			// Remove the new field to represent the pre-feature released token schema.
			require.NoError(t, db.Migrator().DropColumn(&model.Token{}, "default_model"))
			require.NoError(t, db.Table("tokens").Create(map[string]any{"user_id": 9, "key": "legacyfixture", "name": "legacy", "group": "default"}).Error)
			for range 2 {
				require.NoError(t, db.AutoMigrate(&model.Token{}))
			}
			var token model.Token
			require.NoError(t, db.Where("name = ?", "legacy").First(&token).Error)
			assert.Empty(t, token.DefaultModel)
			token.DefaultModel = "project-primary"
			require.NoError(t, token.UpdateWithDefaultModel(true))
			require.NoError(t, db.First(&token, token.Id).Error)
			assert.Equal(t, "project-primary", token.DefaultModel)
			assert.True(t, db.Migrator().HasIndex(&model.Token{}, "Key"))
			require.NoError(t, db.Create(&model.Log{UserId: 9, TokenId: token.Id, Type: model.LogTypeConsume, ModelName: "project-primary", CreatedAt: 20}).Error)
			usage, err := model.LatestTokenModelUsage(9, []int{token.Id})
			require.NoError(t, err)
			require.Len(t, usage, 1)
			assert.Equal(t, "project-primary", usage[0].ModelName)
			require.NoError(t, db.Create(&model.Channel{Id: 1, Name: "channel", Key: "fixture", Status: common.ChannelStatusEnabled}).Error)
			require.NoError(t, db.Create(&model.Ability{Group: "default", Model: "project-primary", ChannelId: 1, Enabled: true}).Error)
			names, err := model.GetAvailableGroupModels([]string{"default"})
			require.NoError(t, err)
			assert.Equal(t, []string{"project-primary"}, names)
		})
	}
}

func TestProjectPolicyDefaultRejectsOtherModelsOnInference(t *testing.T) {
	require.NoError(t, i18n.Init())
	for _, path := range []string{"/v1/chat/completions", "/v1/responses", "/v1/messages", "/v1beta/models/project-secondary:generateContent"} {
		t.Run(path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(recorder)
			c.Request = httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{"model":"project-secondary"}`))
			c.Request.Header.Set("Content-Type", "application/json")
			require.NoError(t, middleware.SetupContextForToken(c, &model.Token{DefaultModel: "project-primary", ModelLimitsEnabled: true, ModelLimits: "project-primary,project-secondary"}))
			middleware.Distribute()(c)
			assert.Equal(t, http.StatusForbidden, recorder.Code)
			assert.Contains(t, recorder.Body.String(), "project-secondary")
		})
	}
}

func TestProjectPolicyTaskSubmissionHasOneUpstreamAttempt(t *testing.T) {
	previousRetries, previousErrorLogs := common.RetryTimes, constant.ErrorLogEnabled
	common.RetryTimes, constant.ErrorLogEnabled = 2, false
	t.Cleanup(func() { common.RetryTimes, constant.ErrorLogEnabled = previousRetries, previousErrorLogs })
	for _, fixture := range []struct {
		name, defaultModel string
		attempts           int32
	}{{"project key", "plugin-model", 1}, {"legacy key", "", 3}} {
		t.Run(fixture.name, func(t *testing.T) {
			var attempts atomic.Int32
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				attempts.Add(1)
				w.WriteHeader(http.StatusInternalServerError)
			}))
			defer upstream.Close()
			c := taskSubmissionTestContext()
			common.SetContextKey(c, constant.ContextKeyTokenDefaultModel, fixture.defaultModel)
			events := []string{}
			info := taskSubmissionRelayInfo(&taskSubmissionTestBilling{events: &events})
			info.LockedChannel.(*model.Channel).Key = "fixture"
			outcome, taskErr := executeTaskSubmissionWith(c, info, func(c *gin.Context, _ *relaycommon.RelayInfo) (*relay.TaskSubmitResult, *taskdto.TaskError) {
				req, err := http.NewRequestWithContext(c.Request.Context(), http.MethodPost, upstream.URL, strings.NewReader(`{}`))
				require.NoError(t, err)
				response, err := upstream.Client().Do(req)
				require.NoError(t, err)
				io.Copy(io.Discard, response.Body)
				response.Body.Close()
				return nil, &taskdto.TaskError{Code: "upstream_failed", Message: "fixture failure", StatusCode: response.StatusCode}
			})
			assert.Nil(t, outcome)
			require.NotNil(t, taskErr)
			assert.Equal(t, http.StatusInternalServerError, taskErr.StatusCode)
			assert.Equal(t, fixture.attempts, attempts.Load())
		})
	}
}
