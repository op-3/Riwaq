package ops

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Postgres runs PostgreSQL's own tools inside the database container, with fixed arguments. Database names come
// from the server itself and are checked; nothing from a request reaches a command line.
type Postgres struct {
	Docker interface {
		Exec(ctx context.Context, service string, cmd, env []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)
	}
}

var databaseName = regexp.MustCompile(`^riwaq_[a-z0-9_]{1,40}$`)

const service = "postgres"

func (p Postgres) psql(ctx context.Context, db, sql string) ([]string, error) {
	var out, errOut bytes.Buffer
	code, err := p.Docker.Exec(ctx, service, []string{"psql", "--username=postgres", "--no-password", "--no-psqlrc", "--tuples-only", "--no-align",
		"--field-separator=|", "--set=ON_ERROR_STOP=1", "--dbname=" + db}, nil, strings.NewReader(sql), &out, &errOut)
	if err != nil {
		return nil, err
	}
	if code != 0 {
		return nil, fmt.Errorf("psql ended with code %d: %s", code, firstLine(errOut.String()))
	}
	var lines []string
	for _, l := range strings.Split(out.String(), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines, nil
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return s[:min(len(s), 300)]
}

// Databases lists Riwaq's databases.
func (p Postgres) Databases(ctx context.Context) ([]string, error) {
	lines, err := p.psql(ctx, "postgres", `SELECT datname FROM pg_database WHERE datname LIKE 'riwaq\_%' ORDER BY 1;`)
	if err != nil {
		return nil, err
	}
	for _, l := range lines {
		if !databaseName.MatchString(l) {
			return nil, fmt.Errorf("unexpected database name %q", l)
		}
	}
	return lines, nil
}

// Size is the size of Riwaq's databases on disk, an upper bound for their dumps.
func (p Postgres) Size(ctx context.Context) (int64, error) {
	lines, err := p.psql(ctx, "postgres", `SELECT coalesce(sum(pg_database_size(datname)), 0) FROM pg_database WHERE datname LIKE 'riwaq\_%';`)
	if err != nil || len(lines) != 1 {
		return 0, errors.Join(err, errors.New("no size"))
	}
	return strconv.ParseInt(lines[0], 10, 64)
}

// countSQL counts the rows of every table, one line per table: "rows|schema.table|count".
const countSQL = `SELECT format('SELECT %L || ''|'' || count(*) FROM %I.%I', 'rows|' || n.nspname || '.' || c.relname, n.nspname, c.relname)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind IN ('r', 'p') AND n.nspname NOT IN ('pg_catalog', 'information_schema') AND n.nspname NOT LIKE 'pg\_toast%'
ORDER BY 1 \gexec
`

func parseCounts(lines []string) map[string]int64 {
	out := map[string]int64{}
	for _, l := range lines {
		f := strings.Split(l, "|")
		if len(f) == 3 && f[0] == "rows" {
			if n, err := strconv.ParseInt(f[2], 10, 64); err == nil {
				out[f[1]] = n
			}
		}
	}
	return out
}

// Count counts the rows of every table of a database.
func (p Postgres) Count(ctx context.Context, db string) (map[string]int64, error) {
	if !databaseName.MatchString(db) {
		return nil, fmt.Errorf("refused database %q", db)
	}
	lines, err := p.psql(ctx, db, countSQL)
	if err != nil {
		return nil, err
	}
	return parseCounts(lines), nil
}

// Dump writes a database in pg_dump's custom format to w, and returns the exact number of rows of each table in
// the dump: both come from one snapshot, which a transaction in a second session holds open meanwhile.
func (p Postgres) Dump(ctx context.Context, db string, w io.Writer) (map[string]int64, error) {
	if !databaseName.MatchString(db) {
		return nil, fmt.Errorf("refused database %q", db)
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	in, feed := io.Pipe()
	outR, outW := io.Pipe()
	var errOut bytes.Buffer
	held := make(chan error, 1)
	go func() {
		code, err := p.Docker.Exec(ctx, service, []string{"psql", "--username=postgres", "--no-password", "--no-psqlrc", "--tuples-only", "--no-align",
			"--field-separator=|", "--set=ON_ERROR_STOP=1", "--dbname=" + db}, nil, in, outW, &errOut)
		if err == nil && code != 0 {
			err = fmt.Errorf("psql ended with code %d: %s", code, firstLine(errOut.String()))
		}
		outW.CloseWithError(errors.Join(err, io.EOF))
		held <- err
	}()
	fail := func(err error) (map[string]int64, error) {
		feed.CloseWithError(err)
		cancel()
		<-held
		return nil, err
	}
	if _, err := io.WriteString(feed, "BEGIN ISOLATION LEVEL REPEATABLE READ READ ONLY;\nSELECT 'snapshot|' || pg_export_snapshot();\n"+countSQL+"SELECT 'ready|';\n"); err != nil {
		return fail(err)
	}
	var snapshot string
	var lines []string
	sc := bufio.NewScanner(outR)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		if s, ok := strings.CutPrefix(l, "snapshot|"); ok {
			snapshot = s
		} else if l == "ready|" {
			break
		} else if l != "" {
			lines = append(lines, l)
		}
	}
	if !regexp.MustCompile(`^[0-9A-F]+-[0-9A-F]+-[0-9]+$`).MatchString(snapshot) {
		return fail(fmt.Errorf("no snapshot from the database (%v): %s", sc.Err(), firstLine(errOut.String())))
	}
	var dumpErr bytes.Buffer
	code, err := p.Docker.Exec(ctx, service, []string{"pg_dump", "--username=postgres", "--no-password", "--format=custom", "--snapshot=" + snapshot, "--dbname=" + db}, nil, nil, w, &dumpErr)
	if err == nil && code != 0 {
		err = fmt.Errorf("pg_dump ended with code %d: %s", code, firstLine(dumpErr.String()))
	}
	if err != nil {
		return fail(err)
	}
	if _, err := io.WriteString(feed, "COMMIT;\n"); err != nil {
		return fail(err)
	}
	feed.Close()
	go io.Copy(io.Discard, outR)
	if err := <-held; err != nil {
		return nil, err
	}
	return parseCounts(lines), nil
}

// Restore replaces a database with a dump: the database is dropped and created again as the dump describes it.
// Nothing may be connected to it; the services using it are stopped first.
func (p Postgres) Restore(ctx context.Context, db string, dump io.Reader) error {
	if !databaseName.MatchString(db) {
		return fmt.Errorf("refused database %q", db)
	}
	if _, err := p.psql(ctx, "postgres", fmt.Sprintf("SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '%s' AND pid <> pg_backend_pid();", db)); err != nil {
		return err
	}
	var errOut bytes.Buffer
	code, err := p.Docker.Exec(ctx, service, []string{"pg_restore", "--username=postgres", "--no-password", "--clean", "--if-exists", "--create", "--exit-on-error", "--dbname=postgres"}, nil, dump, io.Discard, &errOut)
	if err == nil && code != 0 {
		err = fmt.Errorf("pg_restore ended with code %d: %s", code, firstLine(errOut.String()))
	}
	return err
}

// Roles makes sure each role exists and has the password the installation's secrets give it. The passwords reach
// psql on its standard input, never on a command line.
func (p Postgres) Roles(ctx context.Context, passwords map[string]string) error {
	var sql strings.Builder
	sql.WriteString("BEGIN;\n")
	for _, role := range slices.Sorted(maps.Keys(passwords)) {
		if !databaseName.MatchString(role) {
			return fmt.Errorf("refused role %q", role)
		}
		pw := strings.ReplaceAll(passwords[role], "'", "''")
		fmt.Fprintf(&sql, "DO $$ BEGIN IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = '%s') THEN CREATE ROLE %s LOGIN; END IF; END $$;\n", role, role)
		fmt.Fprintf(&sql, "ALTER ROLE %s WITH LOGIN PASSWORD '%s';\n", role, pw)
	}
	sql.WriteString("COMMIT;\n")
	_, err := p.psql(ctx, "postgres", sql.String())
	return err
}

// Drop deletes a product's database and its roles, for good.
func (p Postgres) Drop(ctx context.Context, db, owner, app string) error {
	for _, n := range []string{db, owner, app} {
		if !databaseName.MatchString(n) {
			return fmt.Errorf("refused name %q", n)
		}
	}
	_, err := p.psql(ctx, "postgres", fmt.Sprintf("DROP DATABASE IF EXISTS %s WITH (FORCE);\nDROP ROLE IF EXISTS %s;\nDROP ROLE IF EXISTS %s;\n", db, app, owner))
	return err
}

// Database makes sure a product's database exists, owned by its owner role, closed to everyone else and open for
// connections to its app role. The names are fixed by the Agent and checked again here.
func (p Postgres) Database(ctx context.Context, db, owner, app string) error {
	for _, n := range []string{db, owner, app} {
		if !databaseName.MatchString(n) {
			return fmt.Errorf("refused name %q", n)
		}
	}
	_, err := p.psql(ctx, "postgres", fmt.Sprintf(`SELECT 'CREATE DATABASE %[1]s OWNER %[2]s' WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = '%[1]s') \gexec
REVOKE ALL ON DATABASE %[1]s FROM PUBLIC;
GRANT CONNECT ON DATABASE %[1]s TO %[3]s;
`, db, owner, app))
	return err
}
