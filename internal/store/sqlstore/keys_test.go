package sqlstore

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/cmj0121/cardout/internal/core"
	"github.com/cmj0121/cardout/internal/secret"
)

var (
	masterOld = strings.Repeat("o", 32)
	masterNew = strings.Repeat("n", 32)
)

func wrappedKey(t *testing.T, s *SQL, workspace int64) []byte {
	t.Helper()
	var k []byte
	if err := s.db.QueryRow(s.q("SELECT key_cipher FROM workspaces WHERE id = ?"), workspace).Scan(&k); err != nil {
		t.Fatal(err)
	}
	return k
}

func tokenRow(t *testing.T, s *SQL, hash string) (cipher []byte, version int) {
	t.Helper()
	if err := s.db.QueryRow(s.q("SELECT token_cipher, token_version FROM repos WHERE hash = ?"), hash).Scan(&cipher, &version); err != nil {
		t.Fatal(err)
	}
	return cipher, version
}

func TestCreateWorkspaceDataKey(t *testing.T) {
	ctx := context.Background()
	box := testBox(t, masterNew)
	s := shared(t, WithSecret(box))
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, _ := s.WorkspaceID(ctx, "acme")
	wrapped := wrappedKey(t, s, acme)
	if !bytes.HasPrefix(wrapped, []byte(secret.KeyVersion)) {
		t.Fatalf("key_cipher = %q, want the %s prefix", wrapped, secret.KeyVersion)
	}
	if _, _, err := box.Unwrap(wrapped, workspaceKeyAAD(acme)); err != nil {
		t.Fatalf("Unwrap: %v", err)
	}
	var none *secret.Box
	if _, _, err := none.Unwrap(wrapped, workspaceKeyAAD(acme)); !errors.Is(err, secret.ErrNoSecret) {
		t.Fatalf("without CARDOUT_SECRET: %v", err)
	}
	if _, _, err := testBox(t, masterOld).Unwrap(wrapped, workspaceKeyAAD(acme)); err == nil {
		t.Fatal("a wrong CARDOUT_SECRET opened the data key")
	}

	plain := shared(t)
	if _, err := plain.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	if k := wrappedKey(t, plain, 2); k != nil {
		t.Fatalf("key without a secret = %q", k)
	}
	if up, err := plain.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{}) {
		t.Fatalf("UpgradeKeys without a secret = %+v, %v", up, err)
	}
}

// TestRepoTokenBoundToWorkspace: a token cipher, or a data key, copied to another workspace's
// row does not open there.
func TestRepoTokenBoundToWorkspace(t *testing.T) {
	ctx := context.Background()
	s := shared(t, WithSecret(testBox(t, masterNew)))
	for _, slug := range []string{"team-a", "team-b"} {
		if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: slug, OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
			t.Fatal(err)
		}
	}
	a, _ := s.WorkspaceID(ctx, "team-a")
	b, _ := s.WorkspaceID(ctx, "team-b")
	ra, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/a", Token: new("tok_a"), Workspace: a})
	if err != nil {
		t.Fatal(err)
	}
	rb, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/b", Token: new("tok_b"), Workspace: b})
	if err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, rb.Hash); err != nil || tok != "tok_b" {
		t.Fatalf("RepoToken B = %q, %v", tok, err)
	}
	if _, v := tokenRow(t, s, ra.Hash); v != tokenDataKey {
		t.Fatalf("token_version = %d", v)
	}

	if _, err := s.db.Exec(s.q("UPDATE repos SET (token_cipher, token_salt, token_nonce) = (SELECT token_cipher, token_salt, token_nonce FROM repos WHERE hash = ?) WHERE hash = ?"),
		ra.Hash, rb.Hash); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, rb.Hash); err == nil {
		t.Fatalf("A's token cipher opened in B's repo: %q", tok)
	}
	if _, err := s.db.Exec(s.q("UPDATE repos SET workspace_id = ? WHERE hash = ?"), b, ra.Hash); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, ra.Hash); err == nil {
		t.Fatalf("A's repo moved to B still opened: %q", tok)
	}
	if _, err := s.db.Exec(s.q("UPDATE repos SET workspace_id = ? WHERE hash = ?"), a, ra.Hash); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET key_cipher = ? WHERE id = ?"), wrappedKey(t, s, b), a); err != nil {
		t.Fatal(err)
	}
	if tok, err := s.RepoToken(ctx, ra.Hash); err == nil {
		t.Fatalf("B's data key opened in A: %q", tok)
	}
}

// TestUpgradeKeysReseals: a token stored before data keys reads again after the upgrade, sealed
// with the default workspace's data key.
func TestUpgradeKeysReseals(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	box := testBox(t, masterNew)
	s := openConfig(t, cfg, WithSecret(box))
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/private"})
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := MigrateDownTo(ctx, cfg, 26); err != nil {
		t.Fatal(err)
	}
	db, _, err := connect(cfg)
	if err != nil {
		t.Fatal(err)
	}
	legacy, salt, nonce, _ := box.Seal([]byte("ghp_old"), []byte(r.Hash))
	if _, err := db.Exec(s.q("UPDATE repos SET token_cipher = ?, token_salt = ?, token_nonce = ? WHERE hash = ?"), legacy, salt, nonce, r.Hash); err != nil {
		t.Fatal(err)
	}
	db.Close()

	missing := openConfig(t, cfg)
	if up, err := missing.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{}) {
		t.Fatalf("UpgradeKeys without a secret = %+v, %v", up, err)
	}
	if _, err := missing.RepoToken(ctx, r.Hash); err == nil {
		t.Fatal("a legacy token read without CARDOUT_SECRET")
	}
	missing.Close()

	wrong := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	if up, err := wrong.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{Created: 1, Unreadable: 1}) {
		t.Fatalf("UpgradeKeys with a wrong secret = %+v, %v", up, err)
	}
	if c, v := tokenRow(t, wrong, r.Hash); v != tokenMaster || !bytes.Equal(c, legacy) {
		t.Fatalf("a wrong secret changed the legacy token: version %d", v)
	}
	if _, err := wrong.RepoToken(ctx, r.Hash); err == nil || !strings.Contains(err.Error(), "sealed before workspace data keys") {
		t.Fatalf("legacy RepoToken = %v", err)
	}
	wrong.Close()

	// the wrong secret gave the default workspace a key only it opens; sealing nothing, the key
	// is replaced once the right secret is back
	s = openConfig(t, cfg, WithSecret(box))
	up, err := s.UpgradeKeys(ctx)
	if err != nil || up != (KeyUpgrade{Created: 1, Resealed: 1}) {
		t.Fatalf("UpgradeKeys = %+v, %v", up, err)
	}
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_old" {
		t.Fatalf("RepoToken after the upgrade = %q, %v", tok, err)
	}
	if got := actions(auditOf(t, s, core.DefaultWorkspace)); !slices.Equal(got[len(got)-2:], []string{core.AuditDataKeyReplace, core.AuditDataKeyReseal}) {
		t.Fatalf("audit after the upgrade = %q", got)
	}
	c, v := tokenRow(t, s, r.Hash)
	if v != tokenDataKey || bytes.Equal(c, legacy) {
		t.Fatalf("token after the upgrade: version %d", v)
	}
	k, _, err := box.Unwrap(wrappedKey(t, s, core.DefaultWorkspace), workspaceKeyAAD(core.DefaultWorkspace))
	if err != nil {
		t.Fatal(err)
	}
	var salt2, nonce2 []byte
	if err := s.db.QueryRow(s.q("SELECT token_salt, token_nonce FROM repos WHERE hash = ?"), r.Hash).Scan(&salt2, &nonce2); err != nil {
		t.Fatal(err)
	}
	if plain, err := k.Open(c, salt2, nonce2, repoTokenAAD(core.DefaultWorkspace, r.Hash)); err != nil || string(plain) != "ghp_old" {
		t.Fatalf("not sealed with the default data key: %q, %v", plain, err)
	}
	if up, err := s.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{}) {
		t.Fatalf("second UpgradeKeys = %+v, %v", up, err)
	}
}

// TestUpgradeKeysRotation: with the replaced secret given as previous, the data keys and account
// tokens are sealed again with the new one, a read-only workspace's included, and the
// repository tokens stay as they are.
func TestUpgradeKeysRotation(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/private", Token: new("ghp_repo")})
	if err != nil {
		t.Fatal(err)
	}
	cookie := signIn(t, s, "octo", "gho_account")
	tokenBefore, _ := tokenRow(t, s, r.Hash)
	s.Close()

	rotating, err := secret.New(masterNew, masterOld)
	if err != nil {
		t.Fatal(err)
	}
	s = openConfig(t, cfg, WithSecret(rotating))
	if _, err := s.db.Exec(s.q("UPDATE workspaces SET state = ? WHERE id = ?"), core.StateReadOnly, core.DefaultWorkspace); err != nil {
		t.Fatal(err)
	}
	up, err := s.UpgradeKeys(ctx)
	if err != nil || up != (KeyUpgrade{Rewrapped: 2}) {
		t.Fatalf("UpgradeKeys = %+v, %v", up, err)
	}
	if tokenAfter, _ := tokenRow(t, s, r.Hash); !bytes.Equal(tokenAfter, tokenBefore) {
		t.Fatal("rotating the secret re-sealed a repository token")
	}
	s.Close()

	s = openConfig(t, cfg, WithSecret(testBox(t, masterNew)))
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_repo" {
		t.Fatalf("RepoToken with the new secret = %q, %v", tok, err)
	}
	if tok, err := s.SessionToken(ctx, cookie); err != nil || tok != "gho_account" {
		t.Fatalf("SessionToken with the new secret = %q, %v", tok, err)
	}
	if up, err := s.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{}) {
		t.Fatalf("UpgradeKeys after the rotation = %+v, %v", up, err)
	}
}

func TestDeleteWorkspaceDropsDataKey(t *testing.T) {
	ctx := context.Background()
	s := shared(t, WithSecret(testBox(t, masterNew)))
	if _, err := s.CreateWorkspace(ctx, core.NewWorkspace{Slug: "acme", OwnerID: 101, Owner: "alice", Limit: 3}); err != nil {
		t.Fatal(err)
	}
	acme, _ := s.WorkspaceID(ctx, "acme")
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/private", Token: new("ghp_x"), Workspace: acme})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpgradeKeys(ctx); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(ctx, "acme", "acme", 101); err != nil {
		t.Fatal(err)
	}
	var keys, tokens int
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM workspaces WHERE id = ?"), acme).Scan(&keys); err != nil {
		t.Fatal(err)
	}
	if err := s.db.QueryRow(s.q("SELECT count(*) FROM repos WHERE hash = ? OR workspace_id = ?"), r.Hash, acme).Scan(&tokens); err != nil {
		t.Fatal(err)
	}
	if keys != 0 || tokens != 0 {
		t.Fatalf("after DeleteWorkspace: %d workspace rows, %d repo rows", keys, tokens)
	}
	if k := wrappedKey(t, s, core.DefaultWorkspace); k == nil {
		t.Fatal("the default workspace's key went too")
	}
}

// Rotating the secret seals the refresh token again too.
func TestUpgradeKeysResealsRefreshToken(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	s.Close()
	rotating, err := secret.New(masterNew, masterOld)
	if err != nil {
		t.Fatal(err)
	}
	s = openConfig(t, cfg, WithSecret(rotating))
	if up, err := s.UpgradeKeys(ctx); err != nil || up.Rewrapped != 2 {
		t.Fatalf("UpgradeKeys = %+v, %v; want the token and the refresh token", up, err)
	}
	s.Close()
	s = openConfig(t, cfg, WithSecret(testBox(t, masterNew)))
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g.Token != "ghu_a" || g.RefreshToken != "ghr_a" {
		t.Fatalf("AccountGrant with the new secret = %+v, %v", g, err)
	}
}

// A secret that opens nothing leaves every key and token as it is and counts it: the operator
// set the wrong CARDOUT_SECRET, and the right one must still read them afterwards.
func TestUpgradeKeysLeavesWhatNoSecretOpens(t *testing.T) {
	ctx := context.Background()
	cfg := testDB(t)
	s := openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	r, err := s.CreateRepo(ctx, core.NewRepo{URL: "https://github.com/acme/private", Token: new("ghp_repo")})
	if err != nil {
		t.Fatal(err)
	}
	signInExpiring(t, s, "octo", "ghu_a", "ghr_a", time.Time{}, time.Time{})
	keyBefore := wrappedKey(t, s, core.DefaultWorkspace)
	s.Close()

	s = openConfig(t, cfg, WithSecret(testBox(t, masterNew)))
	// the data key, which seals a repository token, then the account's token and refresh token
	if up, err := s.UpgradeKeys(ctx); err != nil || up != (KeyUpgrade{Unreadable: 3}) {
		t.Fatalf("UpgradeKeys with a wrong secret = %+v, %v; want 3 unreadable and nothing changed", up, err)
	}
	if !bytes.Equal(wrappedKey(t, s, core.DefaultWorkspace), keyBefore) {
		t.Fatal("a data key that still seals a token was replaced")
	}
	s.Close()

	s = openConfig(t, cfg, WithSecret(testBox(t, masterOld)))
	if tok, err := s.RepoToken(ctx, r.Hash); err != nil || tok != "ghp_repo" {
		t.Fatalf("RepoToken with the right secret again = %q, %v", tok, err)
	}
	if g, err := s.AccountGrant(ctx, "octo"); err != nil || g.Token != "ghu_a" || g.RefreshToken != "ghr_a" {
		t.Fatalf("AccountGrant with the right secret again = %+v, %v", g, err)
	}
}
