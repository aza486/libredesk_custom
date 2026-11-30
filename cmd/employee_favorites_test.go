package main

import (
	"encoding/base64"
	"encoding/json"
	"sync"
	"testing"

	"github.com/abhinavxd/libredesk/internal/testutil"
	"github.com/abhinavxd/libredesk/internal/user"
	"github.com/valyala/fasthttp"
	"github.com/zerodha/fastglue"
	"github.com/zerodha/logf"
)

func TestEmployeeFavoritesHTTP(t *testing.T) {
	db := testutil.NewPersonalDB(t, "employee_favorites_http")
	lang := testutil.NewI18n(t)
	lo := logf.New(logf.Opts{})
	users, err := user.New(lang, user.Opts{DB: db, Lo: &lo})
	if err != nil {
		t.Fatal(err)
	}
	app := &App{user: users, i18n: lang, lo: &lo}
	key, secret, err := users.GenerateAPIKey(101)
	if err != nil {
		t.Fatal(err)
	}
	request := func(method, id, credential string) (int, []int) {
		ctx := &fasthttp.RequestCtx{}
		ctx.Request.Header.SetMethod(method)
		ctx.SetUserValue("id", id)
		ctx.Request.Header.Set("Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(credential)))
		if err := auth(handleEmployeeFavorites)(&fastglue.Request{RequestCtx: ctx, Context: app}); err != nil {
			t.Error(err)
		}
		var body struct {
			Data []int `json:"data"`
		}
		if ctx.Response.StatusCode() == 200 {
			if err := json.Unmarshal(ctx.Response.Body(), &body); err != nil {
				t.Error(err)
			}
		}
		return ctx.Response.StatusCode(), body.Data
	}
	credential := key + ":" + secret
	for i := 0; i < 2; i++ {
		if status, ids := request("PUT", "102", credential); status != 200 || len(ids) != 1 {
			t.Fatalf("add %d %v", status, ids)
		}
	}
	// Fresh HTTP requests model reload/relogin/another browser: nothing is client-bound.
	if status, ids := request("GET", "104", credential); status != 200 || len(ids) != 1 || ids[0] != 102 {
		t.Fatalf("reload %d %v", status, ids)
	}
	if ids, err := users.EmployeeFavorites(102, 0, nil); err != nil || len(ids) != 0 {
		t.Fatalf("account isolation %v %v", ids, err)
	}
	if status, _ := request("PUT", "105", credential); status != 400 {
		t.Fatalf("contact accepted %d", status)
	}
	if status, _ := request("GET", "", "invalid:invalid"); status != 401 {
		t.Fatalf("unauthorized %d", status)
	}
	var wg sync.WaitGroup
	for _, id := range []string{"102", "103", "104", "102"} {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			if status, _ := request("PUT", id, credential); status != 200 {
				t.Errorf("parallel %d", status)
			}
		}(id)
	}
	wg.Wait()
	// Reciprocal favorites from two accounts must not deadlock or cross ownership.
	for _, pair := range [][2]int{{101, 102}, {102, 101}} {
		wg.Add(1)
		go func(pair [2]int) {
			defer wg.Done()
			add := true
			if _, err := users.EmployeeFavorites(pair[0], pair[1], &add); err != nil {
				t.Error(err)
			}
		}(pair)
	}
	wg.Wait()
	if _, ids := request("GET", "", credential); len(ids) != 3 {
		t.Fatalf("lost concurrent writes %v", ids)
	}
	for i := 0; i < 2; i++ {
		if status, _ := request("DELETE", "102", credential); status != 200 {
			t.Fatalf("remove %d", status)
		}
	}
	db.MustExec(`UPDATE users SET enabled=false WHERE id=103; UPDATE users SET deleted_at=now() WHERE id=104`)
	if _, ids := request("GET", "", credential); len(ids) != 0 {
		t.Fatalf("inactive visible %v", ids)
	}
	if status, _ := request("PUT", "103", credential); status != 400 {
		t.Fatalf("disabled accepted %d", status)
	}
	if status, _ := request("PUT", "104", credential); status != 400 {
		t.Fatalf("deleted accepted %d", status)
	}
	db.MustExec(`UPDATE users SET enabled=true WHERE id=103`)
	if _, ids := request("GET", "", credential); len(ids) != 0 {
		t.Fatal("favorites resurrected")
	}
	if status, _ := request("PUT", "103", credential); status != 200 {
		t.Fatal("readd failed", status)
	}
	db.MustExec(`DELETE FROM users WHERE id=103`)
	if _, ids := request("GET", "", credential); len(ids) != 0 {
		t.Fatal("hard-deleted favorite retained", ids)
	}
	// A failed transaction must not create a favorite or return success.
	db.MustExec(`ALTER TABLE employee_favorites RENAME TO employee_favorites_unavailable`)
	if status, _ := request("PUT", "102", credential); status != 500 {
		t.Fatal("database failure hidden", status)
	}
	db.MustExec(`ALTER TABLE employee_favorites_unavailable RENAME TO employee_favorites`)
	if _, ids := request("GET", "", credential); len(ids) != 0 {
		t.Fatal("failed write changed favorites", ids)
	}
	db.MustExec(`UPDATE personal_inbox_owners SET user_id=102 WHERE user_id=101; UPDATE inboxes SET owner_user_id=102 WHERE owner_user_id=101; UPDATE users SET enabled=false WHERE id=101`)
	if status, _ := request("GET", "", credential); status != 401 {
		t.Fatalf("disabled owner %d", status)
	}
	if _, err := users.EmployeeFavorites(101, 0, nil); err == nil {
		t.Fatal("disabled owner accepted by manager")
	}
	var remaining int
	if err := db.Get(&remaining, `SELECT count(*) FROM employee_favorites WHERE owner_id=101 OR employee_id=101`); err != nil || remaining != 0 {
		t.Fatal("disabled owner references retained", remaining, err)
	}
}
