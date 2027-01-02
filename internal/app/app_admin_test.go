package app_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/cookiejar"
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

func adminJSON(t *testing.T, base, method, path, token string, payload any) (*http.Response, []byte) {
	t.Helper()
	var body []byte
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal request: %v", err)
		}
		body = encoded
	}
	headers := adminHeaders(token)
	if payload != nil {
		headers["Content-Type"] = "application/json"
	}
	return doRequest(t, &http.Client{Timeout: 5 * time.Second}, method, base+path, body, headers)
}

func loginWithPassword(t *testing.T, base, email, password string) identity.AuthResponse {
	t.Helper()
	response, body := doRequest(t, &http.Client{Timeout: 5 * time.Second}, http.MethodPost,
		base+"/api/v1/auth/login", loginBody(email, password), jsonHeaders())
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login %s: status %d (body %s)", email, response.StatusCode, body)
	}
	return decodeAuth(t, body)
}

func validCreateBusinessPayload(slug, ownerEmail string) map[string]any {
	return map[string]any{
		"name":           "New Shop " + slug,
		"slug":           slug,
		"timezone":       "Asia/Hong_Kong",
		"currency":       "HKD",
		"plan":           "starter",
		"phone":          "+85221234567",
		"whatsapp":       "+85291234567",
		"owner_name":     "Shop Owner",
		"owner_email":    ownerEmail,
		"owner_password": "correct-horse-battery",
	}
}

func countRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int64 {
	t.Helper()
	var count int64
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&count); err != nil {
		t.Fatalf("count rows: %v", err)
	}
	return count
}

func createAdminBusinessThroughAPI(t *testing.T, base, token, slug, ownerEmail, ownerPassword string) string {
	t.Helper()
	payload := validCreateBusinessPayload(slug, ownerEmail)
	payload["owner_password"] = ownerPassword
	response, body := adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", token, payload)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create business status = %d (body %s)", response.StatusCode, body)
	}
	var created struct {
		Data struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil || created.Data.ID == "" {
		t.Fatalf("decode created business: %v (body %s)", err, body)
	}
	return created.Data.ID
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

	for _, query := range []string{"status=unknown", "page=0", "page=107374184", "per_page=101", "q=" + strings.Repeat("x", 101)} {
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
		"page=107374184",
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

func TestAdminDemotedActorLosesAccess(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	targetID := createAdminBusinessThroughAPI(t, base, super.AccessToken,
		"demotion-target", "demotion-target-owner@example.com", "correct-horse-battery")
	if _, err := db.Pool.Exec(context.Background(),
		`UPDATE users SET role = 'shop_admin', business_id = $1::uuid WHERE email = 'super@platform.hk'::citext`,
		targetID,
	); err != nil {
		t.Fatalf("demote super admin: %v", err)
	}
	businessesBefore := countRows(t, db.Pool, `SELECT count(*) FROM businesses`)
	auditBefore := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`)
	businessPath := "/api/v1/admin/businesses/" + targetID
	createPayload := validCreateBusinessPayload("demotion-create", "demotion-create-owner@example.com")
	requests := []struct {
		name    string
		method  string
		path    string
		payload any
	}{
		{"overview", http.MethodGet, "/api/v1/admin/overview", nil},
		{"list", http.MethodGet, "/api/v1/admin/businesses", nil},
		{"detail", http.MethodGet, businessPath, nil},
		{"create", http.MethodPost, "/api/v1/admin/businesses", createPayload},
		{"update", http.MethodPatch, businessPath, map[string]any{"plan": "growth"}},
		{"delete", http.MethodDelete, businessPath, map[string]any{"confirm_name": "New Shop demotion-target"}},
		{"audit", http.MethodGet, "/api/v1/admin/audit-logs", nil},
	}
	for _, request := range requests {
		response, body := adminJSON(t, base, request.method, request.path, super.AccessToken, request.payload)
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s with demoted super token: status %d, want 403 (body %s)", request.name, response.StatusCode, body)
		}
		if envelope := decodeErrorEnvelope(t, body); envelope.Error.Code != "forbidden" {
			t.Errorf("%s demoted code = %q, want forbidden", request.name, envelope.Error.Code)
		}
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM businesses`); after != businessesBefore {
		t.Errorf("businesses after demoted requests = %d, want %d", after, businessesBefore)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`); after != auditBefore {
		t.Errorf("audit rows after demoted requests = %d, want %d", after, auditBefore)
	}
}

func TestAdminCreateBusinessWithFirstOwner(t *testing.T) {
	server, db, logs := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	payload := validCreateBusinessPayload("new-shop", "new-owner@example.com")

	response, body := adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", super.AccessToken, payload)
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("create status = %d (body %s)", response.StatusCode, body)
	}
	var created struct {
		Data struct {
			ID       string  `json:"id"`
			Name     string  `json:"name"`
			Slug     string  `json:"slug"`
			Phone    *string `json:"phone"`
			Whatsapp *string `json:"whatsapp"`
			Owner    *struct {
				ID    string `json:"id"`
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"owner"`
			Usage struct {
				Users int64 `json:"users"`
			} `json:"usage"`
		} `json:"data"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode created business: %v (body %s)", err, body)
	}
	if created.Data.Slug != "new-shop" || created.Data.Phone == nil ||
		*created.Data.Phone != "+85221234567" || created.Data.Whatsapp == nil ||
		*created.Data.Whatsapp != "+85291234567" || created.Data.Owner == nil ||
		created.Data.Owner.Email != "new-owner@example.com" || created.Data.Usage.Users != 1 {
		t.Errorf("created business = %+v", created.Data)
	}
	for _, secret := range []string{"correct-horse-battery", "$argon2id$"} {
		if strings.Contains(string(body), secret) {
			t.Fatalf("create response contains secret material (%q)", secret)
		}
	}
	if strings.Contains(logs.String(), "correct-horse-battery") {
		t.Fatal("request log contains the owner password")
	}

	var phone string
	var ownerRole, ownerStatus, passwordHash string
	var roleCount int64
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT phone_e164 FROM businesses WHERE slug = 'new-shop'`,
	).Scan(&phone); err != nil {
		t.Fatalf("read created business: %v", err)
	}
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT role, status, password_hash FROM users WHERE email = 'new-owner@example.com'`,
	).Scan(&ownerRole, &ownerStatus, &passwordHash); err != nil {
		t.Fatalf("read created owner: %v", err)
	}
	if phone != "+85221234567" || ownerRole != "shop_admin" || ownerStatus != "active" ||
		!strings.HasPrefix(passwordHash, "$argon2id$") {
		t.Errorf("created rows: phone=%q owner=%s/%s hashPrefix=%t", phone, ownerRole, ownerStatus, strings.HasPrefix(passwordHash, "$argon2id$"))
	}
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM users WHERE business_id = (SELECT id FROM businesses WHERE slug = 'new-shop') AND role = 'shop_admin'`,
	).Scan(&roleCount); err != nil {
		t.Fatalf("count created shop admins: %v", err)
	}
	if roleCount != 1 {
		t.Errorf("new shop_admin count = %d, want 1", roleCount)
	}
	var auditCount int64
	var auditEmail string
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*), COALESCE(max(metadata->>'owner_email'), '')
		 FROM audit_logs WHERE business_id = $1::uuid AND action = 'business.created'`,
		created.Data.ID,
	).Scan(&auditCount, &auditEmail); err != nil {
		t.Fatalf("read creation audit: %v", err)
	}
	if auditCount != 1 || auditEmail != "new-owner@example.com" {
		t.Errorf("creation audit count=%d owner_email=%q, want 1/new-owner@example.com", auditCount, auditEmail)
	}

	owner := loginWithPassword(t, base, "new-owner@example.com", "correct-horse-battery")
	if owner.User.Role != "shop_admin" || owner.User.BusinessID == nil || *owner.User.BusinessID != created.Data.ID {
		t.Errorf("created owner login = %+v", owner.User)
	}
}

func TestAdminCreateValidationAndConflicts(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	beforeBusinesses := countRows(t, db.Pool, `SELECT count(*) FROM businesses`)
	beforeUsers := countRows(t, db.Pool, `SELECT count(*) FROM users`)
	beforeAudit := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`)

	invalid := []func(map[string]any){
		func(p map[string]any) { p["name"] = "" },
		func(p map[string]any) { p["slug"] = "Bad Slug" },
		func(p map[string]any) { p["timezone"] = "Mars/Olympus" },
		func(p map[string]any) { p["currency"] = "HK" },
		func(p map[string]any) { p["plan"] = "bad plan" },
		func(p map[string]any) { p["phone"] = "85212345678" },
		func(p map[string]any) { p["whatsapp"] = "85212345678" },
		func(p map[string]any) { p["owner_password"] = "short" },
		func(p map[string]any) { delete(p, "owner_email") },
		func(p map[string]any) { p["extra"] = true },
	}
	for index, mutate := range invalid {
		payload := validCreateBusinessPayload("invalid-shop", "invalid@example.com")
		mutate(payload)
		response, body := adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", super.AccessToken, payload)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid case %d: status %d, want 400 (body %s)", index, response.StatusCode, body)
		}
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM businesses`); after != beforeBusinesses {
		t.Errorf("businesses after invalid creates = %d, want %d", after, beforeBusinesses)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM users`); after != beforeUsers {
		t.Errorf("users after invalid creates = %d, want %d", after, beforeUsers)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`); after != beforeAudit {
		t.Errorf("audit rows after invalid creates = %d, want %d", after, beforeAudit)
	}

	createAdminBusinessThroughAPI(t, base, super.AccessToken, "conflict-shop", "conflict-owner@example.com", "correct-horse-battery")
	duplicateSlug := validCreateBusinessPayload("conflict-shop", "other-owner@example.com")
	response, body := adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", super.AccessToken, duplicateSlug)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate slug status = %d, want 409 (body %s)", response.StatusCode, body)
	}
	duplicateEmail := validCreateBusinessPayload("other-shop", "conflict-owner@example.com")
	response, body = adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", super.AccessToken, duplicateEmail)
	if response.StatusCode != http.StatusConflict {
		t.Fatalf("duplicate email status = %d, want 409 (body %s)", response.StatusCode, body)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM businesses`); after != beforeBusinesses+1 {
		t.Errorf("businesses after conflicts = %d, want %d", after, beforeBusinesses+1)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM users`); after != beforeUsers+1 {
		t.Errorf("users after conflicts = %d, want %d", after, beforeUsers+1)
	}
	if after := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`); after != beforeAudit+1 {
		t.Errorf("audit rows after conflicts = %d, want %d", after, beforeAudit+1)
	}
}

func TestAdminUpdateContactsPlanStatusAndSuspension(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	businessID := createAdminBusinessThroughAPI(t, base, super.AccessToken,
		"update-shop", "update-owner@example.com", "correct-horse-battery")
	path := "/api/v1/admin/businesses/" + businessID

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	ownerClient := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	loginResp, loginPayload := doRequest(t, ownerClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("update-owner@example.com", "correct-horse-battery"), jsonHeaders())
	if loginResp.StatusCode != http.StatusOK {
		t.Fatalf("owner login status = %d (body %s)", loginResp.StatusCode, loginPayload)
	}
	ownerSession := decodeAuth(t, loginPayload)

	auditCount := func(action string) int64 {
		return countRows(t, db.Pool,
			`SELECT count(*) FROM audit_logs WHERE business_id = $1::uuid AND action = $2`, businessID, action)
	}
	response, body := adminJSON(t, base, http.MethodPatch, path, super.AccessToken, map[string]any{"plan": "growth"})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("plan patch status = %d (body %s)", response.StatusCode, body)
	}
	if !strings.Contains(string(body), `"plan":"growth"`) || auditCount("business.plan_changed") != 1 {
		t.Errorf("plan patch body=%s audit=%d", body, auditCount("business.plan_changed"))
	}
	response, body = adminJSON(t, base, http.MethodPatch, path, super.AccessToken,
		map[string]any{"phone": "+85222223333", "whatsapp": "+85292223333"})
	if response.StatusCode != http.StatusOK {
		t.Fatalf("contact patch status = %d (body %s)", response.StatusCode, body)
	}
	if !strings.Contains(string(body), `"phone":"+85222223333"`) || auditCount("business.updated") != 1 {
		t.Errorf("contact patch body=%s audit=%d", body, auditCount("business.updated"))
	}
	var contactFields string
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT metadata->>'fields' FROM audit_logs WHERE business_id = $1::uuid AND action = 'business.updated'`,
		businessID,
	).Scan(&contactFields); err != nil {
		t.Fatalf("read contact audit: %v", err)
	}
	if !strings.Contains(contactFields, "phone") || !strings.Contains(contactFields, "whatsapp") {
		t.Errorf("contact audit fields = %q, want phone and whatsapp", contactFields)
	}
	planAuditBefore := auditCount("business.plan_changed")
	response, _ = adminJSON(t, base, http.MethodPatch, path, super.AccessToken, map[string]any{"plan": "growth"})
	if response.StatusCode != http.StatusOK || auditCount("business.plan_changed") != planAuditBefore {
		t.Errorf("no-op patch status=%d audit changed=%d, want 200/no change", response.StatusCode, auditCount("business.plan_changed"))
	}
	for _, invalidPatch := range []map[string]any{
		{}, {"status": "deleted"}, {"phone": "123"}, {"plan": "bad plan"}, {"unknown": true},
	} {
		response, body := adminJSON(t, base, http.MethodPatch, path, super.AccessToken, invalidPatch)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid patch %v: status %d, want 400 (body %s)", invalidPatch, response.StatusCode, body)
		}
	}

	response, body = adminJSON(t, base, http.MethodPatch, path, super.AccessToken, map[string]any{"status": "suspended"})
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"suspended"`) ||
		auditCount("business.status_changed") != 1 {
		t.Fatalf("suspend patch status=%d body=%s audit=%d", response.StatusCode, body, auditCount("business.status_changed"))
	}
	blockedClient := &http.Client{Timeout: 5 * time.Second}
	blockedResp, blockedBody := doRequest(t, blockedClient, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("update-owner@example.com", "correct-horse-battery"), jsonHeaders())
	if blockedResp.StatusCode != http.StatusForbidden {
		t.Fatalf("suspended owner login status = %d, want 403 (body %s)", blockedResp.StatusCode, blockedBody)
	}
	if envelope := decodeErrorEnvelope(t, blockedBody); envelope.Error.Code != "business_unavailable" {
		t.Errorf("suspended owner login code = %q", envelope.Error.Code)
	}
	refreshResp, _ := doRequest(t, ownerClient, http.MethodPost, base+"/api/v1/auth/refresh", nil, nil)
	if refreshResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("suspended owner refresh status = %d, want 401", refreshResp.StatusCode)
	}
	meResp, _ := doRequest(t, blockedClient, http.MethodGet, base+"/api/v1/me", nil,
		map[string]string{"Authorization": "Bearer " + ownerSession.AccessToken})
	if meResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("suspended owner /me status = %d, want 401", meResp.StatusCode)
	}
	response, body = adminJSON(t, base, http.MethodPatch, path, super.AccessToken, map[string]any{"status": "active"})
	if response.StatusCode != http.StatusOK || !strings.Contains(string(body), `"status":"active"`) {
		t.Fatalf("reactivate patch status=%d body=%s", response.StatusCode, body)
	}
	var missingIdentity int64
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT count(*) FROM audit_logs
		 WHERE business_id = $1::uuid
		 AND (metadata->>'business_name' IS NULL OR metadata->>'slug' IS NULL)`,
		businessID,
	).Scan(&missingIdentity); err != nil {
		t.Fatalf("read audit identity snapshot: %v", err)
	}
	if missingIdentity != 0 {
		t.Errorf("audit entries without a business identity snapshot = %d, want 0", missingIdentity)
	}
	loginWithPassword(t, base, "update-owner@example.com", "correct-horse-battery")
}

func TestAdminMutationAuthorizationAndAuditRollback(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	shop := adminLogin(t, base, "admin@serenity.hk")
	staff := adminLogin(t, base, "staff@serenity.hk")
	var seedID uuid.UUID
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT id FROM businesses WHERE slug = 'serenity-massage'`,
	).Scan(&seedID); err != nil {
		t.Fatalf("read seed business: %v", err)
	}
	createPath := "/api/v1/admin/businesses"
	updatePath := createPath + "/" + seedID.String()
	createPayload := validCreateBusinessPayload("auth-shop", "auth-owner@example.com")

	for name, token := range map[string]string{"anonymous": "", "shop": shop.AccessToken, "staff": staff.AccessToken} {
		response, body := adminJSON(t, base, http.MethodPost, createPath, token, createPayload)
		if response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s create status = %d (body %s)", name, response.StatusCode, body)
		}
		response, body = adminJSON(t, base, http.MethodPatch, updatePath, token, map[string]any{"plan": "growth"})
		if response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s update status = %d (body %s)", name, response.StatusCode, body)
		}
	}

	if _, err := db.Pool.Exec(context.Background(),
		`UPDATE users SET status = 'disabled' WHERE email = 'super@platform.hk'::citext`,
	); err != nil {
		t.Fatalf("disable super admin: %v", err)
	}
	response, body := adminJSON(t, base, http.MethodPost, createPath, super.AccessToken, createPayload)
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("stale super create status = %d, want 403 (body %s)", response.StatusCode, body)
	}
	response, body = adminJSON(t, base, http.MethodPatch, updatePath, super.AccessToken, map[string]any{"plan": "growth"})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("stale super update status = %d, want 403 (body %s)", response.StatusCode, body)
	}
}

func TestAdminAuditInsertFailureRollsBack(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION test_fail_audit_insert() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'forced audit failure'; END
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER test_fail_audit_insert BEFORE INSERT ON audit_logs
		FOR EACH ROW EXECUTE FUNCTION test_fail_audit_insert();
	`); err != nil {
		t.Fatalf("install audit failure trigger: %v", err)
	}
	defer func() {
		_, _ = db.Pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS test_fail_audit_insert ON audit_logs; DROP FUNCTION IF EXISTS test_fail_audit_insert();`)
	}()

	businessesBefore := countRows(t, db.Pool, `SELECT count(*) FROM businesses`)
	usersBefore := countRows(t, db.Pool, `SELECT count(*) FROM users`)
	auditBefore := countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`)
	response, body := adminJSON(t, base, http.MethodPost, "/api/v1/admin/businesses", super.AccessToken,
		validCreateBusinessPayload("rollback-shop", "rollback-owner@example.com"))
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("create with failing audit status = %d, want 500 (body %s)", response.StatusCode, body)
	}
	if countRows(t, db.Pool, `SELECT count(*) FROM businesses`) != businessesBefore ||
		countRows(t, db.Pool, `SELECT count(*) FROM users`) != usersBefore ||
		countRows(t, db.Pool, `SELECT count(*) FROM audit_logs`) != auditBefore {
		t.Error("failed audit create left partial business/user/audit rows")
	}
	var seedID uuid.UUID
	if err := db.Pool.QueryRow(ctx, `SELECT id FROM businesses WHERE slug = 'serenity-massage'`).Scan(&seedID); err != nil {
		t.Fatalf("read seed business: %v", err)
	}
	response, body = adminJSON(t, base, http.MethodPatch, "/api/v1/admin/businesses/"+seedID.String(), super.AccessToken,
		map[string]any{"plan": "growth"})
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("update with failing audit status = %d, want 500 (body %s)", response.StatusCode, body)
	}
	var plan string
	if err := db.Pool.QueryRow(ctx, `SELECT plan FROM businesses WHERE id = $1::uuid`, seedID.String()).Scan(&plan); err != nil {
		t.Fatalf("read seed plan: %v", err)
	}
	if plan != "starter" {
		t.Errorf("plan after failed audit update = %q, want starter", plan)
	}
}

func seedDeletableTenant(t *testing.T, db *pgxpool.Pool, businessID uuid.UUID) {
	t.Helper()
	ctx := context.Background()
	insertAdminTenantRows(t, db, businessID, "delete")
	var staffID, serviceID, ownerID uuid.UUID
	if err := db.QueryRow(ctx, `SELECT id FROM staff WHERE business_id = $1::uuid LIMIT 1`, businessID.String()).Scan(&staffID); err != nil {
		t.Fatalf("select tenant staff: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT id FROM services WHERE business_id = $1::uuid LIMIT 1`, businessID.String()).Scan(&serviceID); err != nil {
		t.Fatalf("select tenant service: %v", err)
	}
	if err := db.QueryRow(ctx, `SELECT id FROM users WHERE business_id = $1::uuid AND role = 'shop_admin' ORDER BY created_at LIMIT 1`, businessID.String()).Scan(&ownerID); err != nil {
		t.Fatalf("select tenant owner: %v", err)
	}
	if _, err := db.Exec(ctx,
		`INSERT INTO staff_services (business_id, staff_id, service_id) VALUES ($1::uuid, $2::uuid, $3::uuid)`,
		businessID.String(), staffID.String(), serviceID.String(),
	); err != nil {
		t.Fatalf("insert tenant staff_services: %v", err)
	}
	if _, err := db.Exec(ctx,
		`INSERT INTO staff_working_hours (id, business_id, staff_id, weekday, start_time, end_time)
		 VALUES ($1::uuid, $2::uuid, $3::uuid, 1, '09:00', '17:00')`,
		uuid.NewString(), businessID.String(), staffID.String(),
	); err != nil {
		t.Fatalf("insert tenant working hours: %v", err)
	}
	if _, err := db.Exec(ctx,
		`INSERT INTO user_sessions (id, user_id, refresh_token_hash, expires_at)
		 VALUES ($1::uuid, $2::uuid, $3, now() + interval '1 day')`,
		uuid.NewString(), ownerID.String(), []byte("delete-session-"+uuid.NewString()),
	); err != nil {
		t.Fatalf("insert tenant session: %v", err)
	}
}

func TestAdminPermanentDeleteCascadeAndConfirmation(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	shop := adminLogin(t, base, "admin@serenity.hk")
	staff := adminLogin(t, base, "staff@serenity.hk")
	businessID := createAdminBusinessThroughAPI(t, base, super.AccessToken,
		"delete-shop", "delete-owner@example.com", "correct-horse-battery")
	seedDeletableTenant(t, db.Pool, uuid.MustParse(businessID))
	path := "/api/v1/admin/businesses/" + businessID
	confirm := map[string]any{"confirm_name": "New Shop delete-shop"}

	for name, token := range map[string]string{"anonymous": "", "shop": shop.AccessToken, "staff": staff.AccessToken} {
		response, body := adminJSON(t, base, http.MethodDelete, path, token, confirm)
		if response.StatusCode != http.StatusUnauthorized && response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s delete status = %d (body %s)", name, response.StatusCode, body)
		}
	}
	for _, invalid := range []map[string]any{
		{},
		{"confirm_name": "wrong"},
		{"confirm_name": "New Shop delete-shop", "extra": true},
	} {
		response, body := adminJSON(t, base, http.MethodDelete, path, super.AccessToken, invalid)
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("invalid delete %v: status %d, want 400 (body %s)", invalid, response.StatusCode, body)
		}
	}
	if countRows(t, db.Pool, `SELECT count(*) FROM businesses WHERE id = $1::uuid`, businessID) != 1 {
		t.Fatal("business was deleted by a failed confirmation")
	}

	var ownerUserID uuid.UUID
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT id FROM users WHERE business_id = $1::uuid LIMIT 1`, businessID,
	).Scan(&ownerUserID); err != nil {
		t.Fatalf("select a tenant user: %v", err)
	}
	response, body := adminJSON(t, base, http.MethodDelete, path, super.AccessToken, confirm)
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("delete status = %d, want 204 (body %s)", response.StatusCode, body)
	}
	for _, query := range []string{
		`SELECT count(*) FROM businesses WHERE id = $1::uuid`,
		`SELECT count(*) FROM users WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM staff WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM services WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM clients WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM staff_services WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM staff_working_hours WHERE business_id = $1::uuid`,
	} {
		if count := countRows(t, db.Pool, query, businessID); count != 0 {
			t.Errorf("tenant rows remain for query %q: count=%d", query, count)
		}
	}
	if countRows(t, db.Pool, `SELECT count(*) FROM user_sessions WHERE user_id = $1::uuid`, ownerUserID.String()) != 0 {
		t.Error("tenant sessions remain after delete")
	}
	if countRows(t, db.Pool, `SELECT count(*) FROM businesses WHERE slug = 'serenity-massage'`) != 1 {
		t.Error("unrelated seed business was affected by delete")
	}
	var businessRef *string
	var metadataName string
	if err := db.Pool.QueryRow(context.Background(),
		`SELECT business_id::text, metadata->>'business_name'
		 FROM audit_logs WHERE entity_id = $1::uuid AND action = 'business.deleted'`,
		businessID,
	).Scan(&businessRef, &metadataName); err != nil {
		t.Fatalf("read delete audit row: %v", err)
	}
	if businessRef != nil || metadataName != "New Shop delete-shop" {
		t.Errorf("delete audit business_id=%v metadata_name=%q, want null/New Shop delete-shop", businessRef, metadataName)
	}
	blockedResp, blockedBody := doRequest(t, &http.Client{Timeout: 5 * time.Second}, http.MethodPost, base+"/api/v1/auth/login",
		loginBody("delete-owner@example.com", "correct-horse-battery"), jsonHeaders())
	if blockedResp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("deleted owner login status = %d, want 401 (body %s)", blockedResp.StatusCode, blockedBody)
	}
	response, body = adminJSON(t, base, http.MethodDelete, path, super.AccessToken, confirm)
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("repeated delete status = %d, want 404 (body %s)", response.StatusCode, body)
	}
	for _, missingID := range []string{uuid.NewString(), "not-a-uuid"} {
		response, body = adminJSON(t, base, http.MethodDelete, "/api/v1/admin/businesses/"+missingID, super.AccessToken, confirm)
		if response.StatusCode != http.StatusNotFound {
			t.Fatalf("missing delete id=%q status = %d, want 404 (body %s)", missingID, response.StatusCode, body)
		}
	}
}

func TestAdminDeleteRequiresCurrentSuperAdmin(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	businessID := createAdminBusinessThroughAPI(t, base, super.AccessToken,
		"stale-delete", "stale-delete@example.com", "correct-horse-battery")
	if _, err := db.Pool.Exec(context.Background(),
		`UPDATE users SET status = 'disabled' WHERE email = 'super@platform.hk'::citext`,
	); err != nil {
		t.Fatalf("disable super admin: %v", err)
	}
	response, body := adminJSON(t, base, http.MethodDelete, "/api/v1/admin/businesses/"+businessID,
		super.AccessToken, map[string]any{"confirm_name": "New Shop stale-delete"})
	if response.StatusCode != http.StatusForbidden {
		t.Fatalf("stale super delete status = %d, want 403 (body %s)", response.StatusCode, body)
	}
	if countRows(t, db.Pool, `SELECT count(*) FROM businesses WHERE id = $1::uuid`, businessID) != 1 {
		t.Error("stale super admin deleted the business")
	}
}

func TestAdminDeleteAuditFailureRollsBack(t *testing.T) {
	server, db, _ := newTestServer(t, nil)
	base := server.URL
	super := adminLogin(t, base, "super@platform.hk")
	businessID := createAdminBusinessThroughAPI(t, base, super.AccessToken,
		"delete-rollback", "delete-rollback@example.com", "correct-horse-battery")
	seedDeletableTenant(t, db.Pool, uuid.MustParse(businessID))
	ctx := context.Background()
	if _, err := db.Pool.Exec(ctx, `
		CREATE OR REPLACE FUNCTION test_fail_delete_audit() RETURNS trigger AS $$
		BEGIN RAISE EXCEPTION 'forced delete audit failure'; END
		$$ LANGUAGE plpgsql;
		CREATE TRIGGER test_fail_delete_audit BEFORE INSERT ON audit_logs
		FOR EACH ROW EXECUTE FUNCTION test_fail_delete_audit();
	`); err != nil {
		t.Fatalf("install delete audit failure trigger: %v", err)
	}
	defer func() {
		_, _ = db.Pool.Exec(context.Background(), `DROP TRIGGER IF EXISTS test_fail_delete_audit ON audit_logs; DROP FUNCTION IF EXISTS test_fail_delete_audit();`)
	}()
	response, body := adminJSON(t, base, http.MethodDelete, "/api/v1/admin/businesses/"+businessID,
		super.AccessToken, map[string]any{"confirm_name": "New Shop delete-rollback"})
	if response.StatusCode != http.StatusInternalServerError {
		t.Fatalf("delete with failing audit status = %d, want 500 (body %s)", response.StatusCode, body)
	}
	for _, query := range []string{
		`SELECT count(*) FROM businesses WHERE id = $1::uuid`,
		`SELECT count(*) FROM users WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM staff WHERE business_id = $1::uuid`,
		`SELECT count(*) FROM staff_services WHERE business_id = $1::uuid`,
	} {
		if countRows(t, db.Pool, query, businessID) == 0 {
			t.Errorf("delete rollback left query empty: %s", query)
		}
	}
}
