package git_sync

import (
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/stretchr/testify/require"
)

func TestEnforceCSRF(t *testing.T) {
	SetAuthRuntime(AuthRuntime{CSRFCookie: "gf_csrf"})
	c := &app.RequestContext{}
	c.Request.Header.SetMethod(consts.MethodPost)
	c.Request.Header.SetCookie("gf_csrf", "abc")
	c.Request.Header.Set("X-CSRF-Token", "abc")
	require.True(t, EnforceCSRF(c))

	c2 := &app.RequestContext{}
	c2.Request.Header.SetMethod(consts.MethodPost)
	c2.Request.Header.SetCookie("gf_csrf", "abc")
	c2.Request.Header.Set("X-CSRF-Token", "nope")
	require.False(t, EnforceCSRF(c2))

	c3 := &app.RequestContext{}
	c3.Request.Header.SetMethod(consts.MethodGet)
	require.True(t, EnforceCSRF(c3))
}
