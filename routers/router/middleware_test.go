package router_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ethanrous/weblens/modules/wlog"
	"github.com/ethanrous/weblens/routers/router"
	"github.com/ethanrous/weblens/services/ctxservice"
	"github.com/stretchr/testify/assert"
)

func TestWithBody(t *testing.T) {
	type params struct {
		Name string `json:"name"`
	}

	for body, name := range map[string]string{`{"name": "a"}`: "a", `{}`: "", "": "not called", `{"name": `: "not called", `{"name": 1}`: "not called"} {
		got := "not called"
		handler := router.WithBody(func(_ ctxservice.RequestContext, p params) { got = p.Name })

		resp := httptest.NewRecorder()
		handler(ctxservice.RequestContext{
			AppContext: ctxservice.NewAppContext(ctxservice.NewBasicContext(t.Context(), wlog.NewZeroLogger())),
			Req:        httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)),
			W:          resp,
		})

		assert.Equal(t, name, got, body)

		if name == "not called" {
			assert.Equal(t, http.StatusBadRequest, resp.Code, body)
			assert.Contains(t, resp.Body.String(), "request body")
		}
	}
}
