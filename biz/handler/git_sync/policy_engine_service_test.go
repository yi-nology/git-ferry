package git_sync

import (
	"net/http"
	"testing"

	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/stretchr/testify/require"
)

// TestTaskAttemptsParamAndEmptyResult task 必填;未知任务返回空集(不 500)。
func TestTaskAttemptsParamAndEmptyResult(t *testing.T) {
	h := server.New()
	h.GET("/api/v1/ops/task-attempts", TaskAttempts)

	w := ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/ops/task-attempts", nil)
	require.Equal(t, http.StatusBadRequest, w.Code, "缺 task 必须 400")

	w = ut.PerformRequest(h.Engine, http.MethodGet, "/api/v1/ops/task-attempts?task=no-such-task", nil)
	require.Equal(t, http.StatusOK, w.Code)
	require.Contains(t, w.Body.String(), `"data":[]`)
}
