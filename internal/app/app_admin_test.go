package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"bookingsys/internal/modules/identity"
)

func adminLogin(t *testing.T, base, email string) identity.AuthResponse {
	t.Helper()
	response, body := doRequest(t, &http.Client{Timeout: 5 * time.Second}, http.MethodPost,
		base+"/api/v1/auth/login", loginBody(email, "password"), jsonHeaders())
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login %s: status %d (body %s)", email, response.StatusCode, body)
	}
	return decodeAuth(t, body)
}

func adminHeaders(token string) map[string]string {
	return map[string]string{"Authorization": "Bearer " + token}
}

func adminGet(t *testing.T, base, path, token string) (*http.Response, []byte) {
	t.Helper()
	headers := adminHeaders(token)
	return doRequest(t, &http.Client{Timeout: 5 * time.Second}, http.MethodGet, base+path, nil, headers)
}

func insertAdminBusiness(t *testing.T, pool *pgxpool.Pool, name, slug, plan, status string) uuid.UUID {
	t.Helper()
	id := uuid.New()
	if _, err := pool.Exec(context.Background(),
		`INSERT INTO businesses (id, name, slug, plan, status, phone_e164, whatsapp_e164)
		 VALUES ($1::uuid, $2, $3, $4, $5, '+85221234567', '+85291234567')`,
		id.String(), name, slug, plan, status,
	); err != nil {
		t.Fatalf("insert admin business: %v", err)
	}
	return id
}

func insertAdminTenantRows(t *testing.T, pool *pgxpool.Pool, businessID uuid.UUID, suffix string) {
	t.Helper()
	ctx := context.Background()
	ownerID := uuid.New()
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', $4, 'shop_admin', 'active')`,
		ownerID.String(), businessID.String(), "owner-"+suffix+"@example.com", "Owner "+suffix,
	); err != nil {
		t.Fatalf("insert admin owner: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO users (id, business_id, email, password_hash, name, role, status)
		 VALUES ($1::uuid, $2::uuid, $3::citext, 'hash', $4, 'staff', 'active')`,
		uuid.NewString(), businessID.String(), "staff-"+suffix+"@example.com", "Staff "+suffix,
	); err != nil {
		t.Fatalf("insert admin staff user: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO staff (id, business_id, display_name) VALUES ($1::uuid, $2::uuid, $3)`,
		uuid.NewString(), businessID.String(), "Staff "+suffix,
	); err != nil {
		t.Fatalf("insert admin staff: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO services (id, business_id, name, duration_minutes, price_minor)
		 VALUES ($1::uuid, $2::uuid, $3, 60, 50000)`,
		uuid.NewString(), businessID.String(), "Service "+suffix,
	); err != nil {
		t.Fatalf("insert admin service: %v", err)
	}
	if _, err := pool.Exec(ctx,
		`INSERT INTO clients (id, business_id, phone_e164, name) VALUES ($1::uuid, $2::uuid, $3, $4)`,
		uuid.NewString(), businessID.String(), "+8529000000"+suffix, "Client "+suffix,
	); err != nil {
		t.Fatalf("insert admin client: %v", err)
	}
}

func TestAdminReadAccessAndActorRecheck(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	var seedBusinessID uuid.UUID
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT id FROM businesses WHERE slug = 'serenity-massage'`,
	).Scan(&seedBusinessID); err != nil {
		t.Fatalf("read seed business: %v", err)
	}

	super := adminLogin(t, base, "super@platform.hk")
	shop := adminLogin(t, base, "admin@serenity.hk")
	staff := adminLogin(t, base, "staff@serenity.hk")
	paths := []string{
		"/api/v1/admin/overview",
		"/api/v1/admin/businesses",
		"/api/v1/admin/businesses/" + seedBusinessID.String(),
		"/api/v1/admin/audit-logs",
	}

	anonymous, anonymousBody := adminGet(t, base, paths[0], "")
	if anonymous.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous status = %d, want 401", anonymous.StatusCode)
	}
	if envelope := decodeErrorEnvelope(t, anonymousBody); envelope.Error.Code != "unauthorized" {
		t.Errorf("anonymous code = %q, want unauthorized", envelope.Error.Code)
	}
	for _, token := range []string{shop.AccessToken, staff.AccessToken} {
		for _, path := range paths {
			response, body := adminGet(t, base, path, token)
			if response.StatusCode != http.StatusForbidden {
				t.Fatalf("%s with non-admin token: status %d, want 403 (body %s)", path, response.StatusCode, body)
			}
			if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "forbidden" {
				t.Errorf("%s non-admin code = %q, want forbidden", path, envelope.Error.Code)
			}
		}
	}
	for _, path := range paths {
		response, body := adminGet(t, base, path, super.AccessToken)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("%s with super token: status %d (body %s)", path, response.StatusCode, body)
		}
	}

}

func TestAdminOverviewAndBusinessReads(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	ceo := adminLogin(t, base, "super@platform.hk")
	ctx := context.Background()

	secondID := insertAdminBusiness(t, db.Pool, "Second Shop", "second-shop", "growth", "active")
	insertAdminTenantRows(t, db.Pool, secondID, "second")
	deletedID := insertAdminBusiness(t, db.Pool, "Deleted Shop", "deleted-shop", "starter", "active")
	insertAdminTenantRows(t, db.Pool, deletedID, "deleted")
	if _, err := db.Pool.Exec(ctx, `UPDATE businesses SET deleted_at = now() WHERE id = $1::uuid`, deletedID.String()); err != nil {
		t.Fatalf("soft delete business: %v", err)
	}

	var overview struct {
		Data struct {
			Counts struct {
				ActiveBusinesses    int64 `json:"active_businesses"`
				SuspendedBusinesses int64 `json:"suspended_businesses"`
				Clients             int64 `json:"clients"`
				Staff               int64 `json:"staff"`
			} `json:"counts"`
		} `json:"data"`
	}
	response, body := adminGet(t, base, "/api/v1/admin/overview", ceo.AccessToken)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("overview status = %d (body %s)", response.StatusCode, body)
	}
	if err := json.Unmarshal(body, &overview); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if overview.Data.Counts.ActiveBusinesses != 2 || overview.Data.Counts.SuspendedBusinesses != 0 ||
		overview.Data.Counts.Clients != 1 || overview.Data.Counts.Staff != 2 {
		t.Errorf("overview counts = %+v, want active=2 suspended=0 clients=1 staff=2", overview.Data.Counts)
	}

	if _, err := db.Pool.Exec(ctx, `UPDATE businesses SET status = 'suspended' WHERE id = $1::uuid`, secondID.String()); err != nil {
		t.Fatalf("suspend second business: %v", err)
	}
	response, body = adminGet(t, base, "/api/v1/admin/overview", ceo.AccessToken)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("suspended overview status = %d (body %s)", response.StatusCode, body)
	}
	if err := json.Unmarshal(body, &overview); err != nil {
		t.Fatalf("decode suspended overview: %v", err)
	}
	if overview.Data.Counts.ActiveBusinesses != 1 || overview.Data.Counts.SuspendedBusinesses != 1 {
		t.Errorf("suspended overview counts = %+v, want active=1 suspended=1", overview.Data.Counts)
	}

	list := func(query string) struct {
		Data struct {
			Items []struct {
				ID         string  `json:"id"`
				Name       string  `json:"name"`
				Slug       string  `json:"slug"`
				Phone      *string `json:"phone"`
				Whatsapp   *string `json:"whatsapp"`
				Plan       string  `json:"plan"`
				Status     string  `json:"status"`
				OwnerName  *string `json:"owner_name"`
				OwnerEmail *string `json:"owner_email"`
				StaffCount int64   `json:"staff_count"`
				CreatedAt  string  `json:"created_at"`
				UpdatedAt  string  `json:"updated_at"`
			} `json:"items"`
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int   `json:"total_pages"`
		} `json:"data"`
	} {
		t.Helper()
		response, body := adminGet(t, base, "/api/v1/admin/businesses?"+query, ceo.AccessToken)
		if response.StatusCode != http.StatusOK {
			t.Fatalf("list %q status = %d (body %s)", query, response.StatusCode, body)
		}
		var result struct {
			Data struct {
				Items []struct {
					ID         string  `json:"id"`
					Name       string  `json:"name"`
					Slug       string  `json:"slug"`
					Phone      *string `json:"phone"`
					Whatsapp   *string `json:"whatsapp"`
					Plan       string  `json:"plan"`
					Status     string  `json:"status"`
					OwnerName  *string `json:"owner_name"`
					OwnerEmail *string `json:"owner_email"`
					StaffCount int64   `json:"staff_count"`
					CreatedAt  string  `json:"created_at"`
					UpdatedAt  string  `json:"updated_at"`
				} `json:"items"`
				Page       int   `json:"page"`
				PerPage    int   `json:"per_page"`
				Total      int64 `json:"total"`
				TotalPages int   `json:"total_pages"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &result); err != nil {
			t.Fatalf("decode list: %v", err)
		}
		return result
	}

	for _, query := range []string{"q=second-shop", "q=Second+Shop", "q=%2B85221234567", "q=owner-second%40example.com"} {
		result := list(query)
		if result.Data.Total != 1 || len(result.Data.Items) != 1 || result.Data.Items[0].ID != secondID.String() {
			t.Errorf("search %q: total=%d items=%+v, want second shop only", query, result.Data.Total, result.Data.Items)
		}
	}
	result := list("status=suspended&per_page=1&page=1")
	if result.Data.Total != 1 || len(result.Data.Items) != 1 || result.Data.Items[0].Status != "suspended" {
		t.Errorf("status filter = %+v, want one suspended shop", result.Data)
	}
	if result.Data.Items[0].Name != "Second Shop" || result.Data.Items[0].Phone == nil ||
		*result.Data.Items[0].Phone != "+85221234567" || result.Data.Items[0].OwnerEmail == nil ||
		*result.Data.Items[0].OwnerEmail != "owner-second@example.com" || result.Data.Items[0].StaffCount != 1 {
		t.Errorf("company summary fields = %+v", result.Data.Items[0])
	}
	result = list("status=active")
	if result.Data.Total != 1 {
		t.Errorf("active filter total = %d, want 1 (deleted shop excluded)", result.Data.Total)
	}

	for _, query := range []string{"status=unknown", "page=0", "per_page=101", "q=" + strings.Repeat("x", 101)} {
		response, body := adminGet(t, base, "/api/v1/admin/businesses?"+query, ceo.AccessToken)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad list query %q: status %d, want 400 (body %s)", query, response.StatusCode, body)
		}
	}

	var detail struct {
		Data struct {
			ID       string  `json:"id"`
			Name     string  `json:"name"`
			Slug     string  `json:"slug"`
			Timezone string  `json:"timezone"`
			Currency string  `json:"currency"`
			Phone    *string `json:"phone"`
			Whatsapp *string `json:"whatsapp"`
			Owner    *struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"owner"`
			Usage struct {
				Staff    int64 `json:"staff"`
				Services int64 `json:"services"`
				Clients  int64 `json:"clients"`
				Users    int64 `json:"users"`
			} `json:"usage"`
		} `json:"data"`
	}
	response, body = adminGet(t, base, "/api/v1/admin/businesses/"+secondID.String(), ceo.AccessToken)
	if response.StatusCode != http.StatusOK {
		t.Fatalf("detail status = %d (body %s)", response.StatusCode, body)
	}
	if err := json.Unmarshal(body, &detail); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if detail.Data.Name != "Second Shop" || detail.Data.Owner == nil ||
		detail.Data.Owner.Email != "owner-second@example.com" || detail.Data.Phone == nil ||
		*detail.Data.Phone != "+85221234567" || detail.Data.Usage.Staff != 1 ||
		detail.Data.Usage.Services != 1 || detail.Data.Usage.Clients != 1 || detail.Data.Usage.Users != 2 {
		t.Errorf("detail = %+v", detail.Data)
	}
	for _, id := range []string{uuid.NewString(), deletedID.String(), "nope"} {
		response, body := adminGet(t, base, "/api/v1/admin/businesses/"+id, ceo.AccessToken)
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("missing detail %q: status %d, want 404 (body %s)", id, response.StatusCode, body)
		}
	}
}

func TestAdminAuditListFiltersAndPagination(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	ceo := adminLogin(t, base, "super@platform.hk")
	owner := adminLogin(t, base, "admin@serenity.hk")
	ctx := context.Background()

	var seedBusinessID uuid.UUID
	if err := db.Pool.QueryRow(ctx,
		`SELECT id FROM businesses WHERE slug = 'serenity-massage'`,
	).Scan(&seedBusinessID); err != nil {
		t.Fatalf("read seed business: %v", err)
	}
	now := time.Now().UTC()
	insertAudit := func(actor string, business *uuid.UUID, action string, at time.Time, metadata string) {
		t.Helper()
		var businessArg any
		if business != nil {
			businessArg = business.String()
		}
		if _, err := db.Pool.Exec(ctx,
			`INSERT INTO audit_logs (id, business_id, actor_user_id, action, entity_type, entity_id, metadata, created_at)
			 VALUES ($1::uuid, $2::uuid, $3::uuid, $4, 'business', $2::uuid, $5::jsonb, $6)`,
			uuid.NewString(), businessArg, actor, action, metadata, at,
		); err != nil {
			t.Fatalf("insert audit row: %v", err)
		}
	}
	insertAudit(ceo.User.ID, &seedBusinessID, "business.created", now.Add(-3*time.Hour), `{"business_name":"Serenity Massage"}`)
	insertAudit(owner.User.ID, &seedBusinessID, "business.plan_changed", now.Add(-2*time.Hour), `{"from":"starter","to":"growth"}`)
	insertAudit(ceo.User.ID, nil, "business.status_changed", now.Add(-1*time.Hour), `{"from":"active","to":"suspended"}`)

	type auditPage struct {
		Data struct {
			Items []struct {
				ID           string          `json:"id"`
				CreatedAt    string          `json:"created_at"`
				ActorName    *string         `json:"actor_name"`
				ActorEmail   *string         `json:"actor_email"`
				Action       string          `json:"action"`
				EntityType   string          `json:"entity_type"`
				EntityID     *string         `json:"entity_id"`
				BusinessID   *string         `json:"business_id"`
				BusinessName *string         `json:"business_name"`
				Metadata     json.RawMessage `json:"metadata"`
				IP           string          `json:"ip"`
			} `json:"items"`
			Page       int   `json:"page"`
			PerPage    int   `json:"per_page"`
			Total      int64 `json:"total"`
			TotalPages int   `json:"total_pages"`
		} `json:"data"`
	}
	get := func(rawQuery string) (int, auditPage, []byte) {
		t.Helper()
		response, body := adminGet(t, base, "/api/v1/admin/audit-logs?"+rawQuery, ceo.AccessToken)
		var page auditPage
		if response.StatusCode == http.StatusOK {
			if err := json.Unmarshal(body, &page); err != nil {
				t.Fatalf("decode audit list: %v", err)
			}
		}
		return response.StatusCode, page, body
	}

	status, page, body := get("")
	if status != http.StatusOK || page.Data.Total != 3 || len(page.Data.Items) != 3 {
		t.Fatalf("all audit logs status=%d total=%d items=%d body=%s", status, page.Data.Total, len(page.Data.Items), body)
	}
	if page.Data.Items[0].Action != "business.status_changed" || page.Data.Items[2].Action != "business.created" {
		t.Errorf("audit order = %s..%s, want newest first", page.Data.Items[0].Action, page.Data.Items[2].Action)
	}
	if page.Data.Items[0].BusinessName != nil || page.Data.Items[0].ActorEmail == nil ||
		*page.Data.Items[0].ActorEmail != "super@platform.hk" {
		t.Errorf("audit nullable/actor fields = %+v", page.Data.Items[0])
	}

	status, page, body = get("action=business.plan_changed")
	if status != http.StatusOK || page.Data.Total != 1 || page.Data.Items[0].ActorEmail == nil ||
		*page.Data.Items[0].ActorEmail != "admin@serenity.hk" {
		t.Errorf("action filter status=%d total=%d body=%s", status, page.Data.Total, body)
	}
	status, page, _ = get("actor=admin%40serenity.hk")
	if status != http.StatusOK || page.Data.Total != 1 || page.Data.Items[0].Action != "business.plan_changed" {
		t.Errorf("actor filter status=%d total=%d", status, page.Data.Total)
	}
	status, page, _ = get("business_id=" + seedBusinessID.String())
	if status != http.StatusOK || page.Data.Total != 2 {
		t.Errorf("business filter status=%d total=%d", status, page.Data.Total)
	}
	from := url.QueryEscape(now.Add(-90 * time.Minute).Format(time.RFC3339))
	to := url.QueryEscape(now.Add(1 * time.Minute).Format(time.RFC3339))
	status, page, _ = get("from=" + from + "&to=" + to)
	if status != http.StatusOK || page.Data.Total != 1 || page.Data.Items[0].Action != "business.status_changed" {
		t.Errorf("date filter status=%d total=%d", status, page.Data.Total)
	}
	status, page, _ = get("per_page=2&page=2")
	if status != http.StatusOK || page.Data.Total != 3 || len(page.Data.Items) != 1 ||
		page.Data.Page != 2 || page.Data.PerPage != 2 || page.Data.TotalPages != 2 {
		t.Errorf("pagination status=%d page=%+v", status, page.Data)
	}

	for _, rawQuery := range []string{
		"action=unknown",
		"business_id=nope",
		"from=not-a-date",
		"page=0",
		"per_page=101",
		"from=" + from + "&to=" + url.QueryEscape(now.Add(-4*time.Hour).Format(time.RFC3339)),
	} {
		response, body := adminGet(t, base, "/api/v1/admin/audit-logs?"+rawQuery, ceo.AccessToken)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("bad audit query %q: status %d, want 400 (body %s)", rawQuery, response.StatusCode, body)
		}
	}
}

func TestAdminActorRecheckOnStaleToken(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	ceo := adminLogin(t, base, "super@platform.hk")
	var seedBusinessID uuid.UUID
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT id FROM businesses WHERE slug = 'serenity-massage'`,
	).Scan(&seedBusinessID); err != nil {
		t.Fatalf("read seed business: %v", err)
	}
	if _, err := db.Pool.Exec(context.Background(),
		`UPDATE users SET status = 'disabled' WHERE email = 'super@platform.hk'::citext`,
	); err != nil {
		t.Fatalf("disable super admin: %v", err)
	}
	for _, path := range []string{
		"/api/v1/admin/overview",
		"/api/v1/admin/businesses",
		"/api/v1/admin/businesses/" + seedBusinessID.String(),
		"/api/v1/admin/audit-logs",
	} {
		response, body := adminGet(t, base, path, ceo.AccessToken)
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s stale super token: status %d, want 403 (body %s)", path, response.StatusCode, body)
		}
		if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "forbidden" {
			t.Errorf("%s stale code = %q, want forbidden", path, envelope.Error.Code)
		}
	}
}
