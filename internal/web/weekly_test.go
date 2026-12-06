// 「我的阅读」页接口的单测。
package web

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/27Aaron/weread-kit/internal/store"
	"github.com/27Aaron/weread-kit/internal/weread"
)

// newBalanceServer 构造桩化官方接口的最小 Server,按请求路径分支返回。
func newBalanceServer(t *testing.T, respond func(path string) *http.Response) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Save(db, &store.Credential{Vid: "v1", RefreshToken: "rt", DeviceID: "dev", AccessToken: "tok"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	client := weread.NewClient()
	client.HTTP.Transport = stubTransport(func(r *http.Request) (*http.Response, error) {
		return respond(r.URL.Path), nil
	})
	return &Server{db: db, client: client}
}

func getBalance(s *Server, vid string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/accounts/"+vid+"/balance", nil)
	req.SetPathValue("vid", vid)
	rec := httptest.NewRecorder()
	s.handleAccountBalance(rec, req)
	return rec
}

// TestAccountBalance 覆盖余额接口的三条路径:小数解析(上游返回如 1.00,
// 整数解析会直接报错)、上游业务错误、未知账号。
func TestAccountBalance(t *testing.T) {
	s := newBalanceServer(t, func(path string) *http.Response {
		if path != "/pay/balance" {
			t.Fatalf("unexpected path %q", path)
		}
		return stubResp(http.StatusOK, `{"balance":1.00,"giftBalance":1.00}`)
	})

	rec := getBalance(s, "v1")
	if rec.Code != http.StatusOK {
		t.Fatalf("code = %d, body = %s, want 200", rec.Code, rec.Body.String())
	}
	var b struct {
		Vid         string  `json:"vid"`
		Balance     float64 `json:"balance"`
		GiftBalance float64 `json:"gift_balance"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &b); err != nil {
		t.Fatalf("响应不是 JSON: %v (%s)", err, rec.Body.String())
	}
	if b.Vid != "v1" || b.Balance != 1 || b.GiftBalance != 1 {
		t.Fatalf("响应 = %+v, want vid=v1 balance=1 gift_balance=1", b)
	}

	// 上游业务错误(如参数被拒)→ 502。
	s2 := newBalanceServer(t, func(path string) *http.Response {
		return stubResp(http.StatusOK, `{"errCode":-2003,"errMsg":"bad request"}`)
	})
	if rec := getBalance(s2, "v1"); rec.Code != http.StatusBadGateway {
		t.Fatalf("业务错误 code = %d, want 502", rec.Code)
	}

	// 未知账号 → 404,且不触达官方接口。
	if rec := getBalance(s, "ghost"); rec.Code != http.StatusNotFound {
		t.Fatalf("ghost code = %d, want 404", rec.Code)
	}
}

// TestAutoClaimSuppressesRejectedChoice 覆盖调度器对 -2417 的抑制:官方拒绝
// 某档位的奖品选择后,同一领取窗口内只记一条日志、不再重复请求;
// 非 -2417 的错误仍逐轮记录。
func TestAutoClaimSuppressesRejectedChoice(t *testing.T) {	queryBody := `{"readdayAwards":[{"awardLevelId":13,"awardStatus":1,"awardChoices":[{"choiceType":1,"awardNum":2}]}],"readtimeAwards":[]}`
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Save(db, &store.Credential{Vid: "v1", RefreshToken: "rt", DeviceID: "dev", AccessToken: "tok"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	if err := store.SetSetting(db, weeklyClaimPrefKey+"v1", `{"13":2}`); err != nil {
		t.Fatalf("SetSetting: %v", err)
	}

	claims := 0
	client := weread.NewClient()
	client.HTTP.Transport = stubTransport(func(r *http.Request) (*http.Response, error) {
		var body struct {
			IsExchangeAward int `json:"isExchangeAward"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.IsExchangeAward == 0 {
			return stubResp(http.StatusOK, queryBody), nil
		}
		claims++
		return stubResp(499, `{"errcode":-2417,"errmsg":"-2417"}`), nil
	})
	s := &Server{db: db, client: client}

	ctx := context.Background()
	s.autoClaimOnce(ctx)
	s.autoClaimOnce(ctx)

	if claims != 1 {
		t.Fatalf("领取请求数 = %d, want 1(第二轮应被 weeklyBlocks 预检拦下)", claims)
	}
	logs, err := store.ListLogs(db, "v1", "warn", 10)
	if err != nil {
		t.Fatalf("ListLogs: %v", err)
	}
	if len(logs) != 1 {
		t.Fatalf("警告日志数 = %d, want 1(第二轮应被抑制): %v", len(logs), logs)
	}
	if !strings.Contains(logs[0].Message, "被官方拒绝") {
		t.Fatalf("日志内容不符: %q", logs[0].Message)
	}
}

// prefServer 构造一个只做本地设置的 Server(领取预约不触达官方接口)。
func prefServer(t *testing.T) *Server {
	t.Helper()
	db, err := store.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	if err := store.Save(db, &store.Credential{Vid: "v1", RefreshToken: "rt", DeviceID: "dev", AccessToken: "tok"}); err != nil {
		t.Fatalf("Save: %v", err)
	}
	return &Server{db: db}
}

func doPref(s *Server, method, vid, body, query string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, "/api/accounts/"+vid+"/weekly/pref"+query, strings.NewReader(body))
	req.Header.Set("content-type", "application/json")
	req.SetPathValue("vid", vid)
	rec := httptest.NewRecorder()
	s.handleWeeklyPref(rec, req)
	return rec
}

// TestWeeklyPrefCancel 覆盖「选中后可以再点一次取消」:POST 保存预约、
// DELETE 取消该档,删空后整条设置被移除(调度器不再为该账号发起查询)。
func TestWeeklyPrefCancel(t *testing.T) {
	s := prefServer(t)

	// 保存两档预约。
	if rec := doPref(s, http.MethodPost, "v1", `{"award_level_id":13,"choice_type":2}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("保存档位 13: code = %d, body = %s", rec.Code, rec.Body.String())
	}
	if rec := doPref(s, http.MethodPost, "v1", `{"award_level_id":7,"choice_type":1}`, ""); rec.Code != http.StatusOK {
		t.Fatalf("保存档位 7: code = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := s.weeklyClaimPrefs("v1"); got["13"] != 2 || got["7"] != 1 {
		t.Fatalf("prefs = %v, want 13→2 7→1", got)
	}

	// 取消其中一档:另一档保留,整条设置仍在。
	rec := doPref(s, http.MethodDelete, "v1", "", "?award_level_id=13")
	if rec.Code != http.StatusOK {
		t.Fatalf("取消档位 13: code = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := s.weeklyClaimPrefs("v1"); len(got) != 1 || got["7"] != 1 {
		t.Fatalf("取消后 prefs = %v, want 仅剩 7→1", got)
	}

	// 取消最后一档:设置项整体删除。
	if rec := doPref(s, http.MethodDelete, "v1", "", "?award_level_id=7"); rec.Code != http.StatusOK {
		t.Fatalf("取消档位 7: code = %d, body = %s", rec.Code, rec.Body.String())
	}
	if got := s.weeklyClaimPrefs("v1"); len(got) != 0 {
		t.Fatalf("取消全部后 prefs = %v, want 空", got)
	}
	if _, err := store.GetSetting(s.db, weeklyClaimPrefKey+"v1"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("删空后设置项应被移除, got err = %v", err)
	}

	// 幂等:再次取消同一档不报错。
	if rec := doPref(s, http.MethodDelete, "v1", "", "?award_level_id=7"); rec.Code != http.StatusOK {
		t.Fatalf("重复取消: code = %d, want 200", rec.Code)
	}
}

// TestWeeklyPrefValidation 覆盖 POST/DELETE 的参数与账号校验。
func TestWeeklyPrefValidation(t *testing.T) {
	s := prefServer(t)
	if rec := doPref(s, http.MethodPost, "v1", `not-json`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("非 JSON: code = %d, want 400", rec.Code)
	}
	if rec := doPref(s, http.MethodPost, "v1", `{"award_level_id":0,"choice_type":2}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("档位为 0: code = %d, want 400", rec.Code)
	}
	if rec := doPref(s, http.MethodPost, "v1", `{"award_level_id":13,"choice_type":9}`, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("奖品类型非法: code = %d, want 400", rec.Code)
	}
	if rec := doPref(s, http.MethodDelete, "v1", "", ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("DELETE 缺少 award_level_id: code = %d, want 400", rec.Code)
	}
	if rec := doPref(s, http.MethodDelete, "ghost", "", "?award_level_id=13"); rec.Code != http.StatusNotFound {
		t.Fatalf("未知账号: code = %d, want 404", rec.Code)
	}
	if rec := doPref(s, http.MethodPost, "ghost", `{"award_level_id":13,"choice_type":2}`, ""); rec.Code != http.StatusNotFound {
		t.Fatalf("未知账号 POST: code = %d, want 404", rec.Code)
	}
}

