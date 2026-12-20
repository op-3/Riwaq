package signin

import (
	"context"
	"fmt"
	"testing"
	"time"

	"riwaq/admin/internal/db"
	"riwaq/admin/internal/testdb"
)

// On a day when many people mistype their password, someone who is locked out must still be among those the
// overview asks the sign-in service about. An earlier query took the 20 with the most failures and lost them.
func TestLockedPersonIsNotCrowdedOut(t *testing.T) {
	ctx, pool := context.Background(), testdb.New(t)
	add := func(email string, wrong int, locked bool, ago time.Duration) {
		t.Helper()
		var id string
		if err := pool.QueryRow(ctx, `INSERT INTO users (email, first_name, last_name, status, keycloak_id) VALUES ($1, 'A', 'B', 'active', $1) RETURNING id::text`, email).Scan(&id); err != nil {
			t.Fatal(err)
		}
		for i := range wrong + 1 {
			result := "wrong"
			if i == wrong {
				if !locked {
					break
				}
				result = "locked"
			}
			if _, err := pool.Exec(ctx, `INSERT INTO signin_events (id, at, user_id, app, session_id, ip, result) VALUES ($1, now() - make_interval(secs => $2), $3, 'riwaq-admin', '', '203.0.113.7', $4)`,
				fmt.Sprint(email, i), ago.Seconds()-float64(i), id, result); err != nil {
				t.Fatal(err)
			}
		}
	}
	add("locked@x.example", 5, true, 20*time.Hour) // long ago, and fewer failures than anyone else
	for i := range 70 {
		add(fmt.Sprintf("busy%d@x.example", i), 9, false, time.Hour)
	}
	rows, err := db.New(pool).MostFailures(ctx, time.Now().Add(-24*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 50 || rows[0].Email != "locked@x.example" || rows[0].Failures != 6 {
		t.Errorf("%d candidates, first %s with %d failures", len(rows), rows[0].Email, rows[0].Failures)
	}
}
