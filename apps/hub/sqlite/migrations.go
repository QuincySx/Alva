package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

func initializeSchema(ctx context.Context, db *sql.DB) error {
	var version, existing int
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version < 0 || version > 13 {
		return errors.New("unsupported Go product database schema; existing data was not modified")
	}
	if version == 0 {
		if err := db.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'`).Scan(&existing); err != nil {
			return err
		}
		if existing != 0 {
			return errors.New("unrecognized unversioned product database; choose a new explicit data directory, existing data was not modified")
		}
	}
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = migrateSchema(ctx, tx, version); err != nil {
		return err
	}
	return tx.Commit()
}

func migrateSchema(ctx context.Context, tx *sql.Tx, version int) error {
	schema := []string{
		`CREATE TABLE IF NOT EXISTS hub_sessions(id TEXT PRIMARY KEY,status TEXT NOT NULL,updated INTEGER NOT NULL,data BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_branches(id TEXT PRIMARY KEY,session TEXT NOT NULL REFERENCES hub_sessions(id),route TEXT NOT NULL,data BLOB NOT NULL,UNIQUE(session,route))`,
		`CREATE INDEX IF NOT EXISTS hub_native_route ON hub_branches(json_extract(data,'$.target.engine_id'),json_extract(data,'$.native_session_id'))`,
		`CREATE TABLE IF NOT EXISTS hub_turns(id TEXT PRIMARY KEY,session TEXT NOT NULL REFERENCES hub_sessions(id),seq INTEGER NOT NULL,status TEXT NOT NULL,data BLOB NOT NULL,UNIQUE(session,seq))`,
		`CREATE TABLE IF NOT EXISTS hub_attempts(id TEXT PRIMARY KEY,session TEXT NOT NULL REFERENCES hub_sessions(id),turn TEXT NOT NULL REFERENCES hub_turns(id),status TEXT NOT NULL,data BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_events(seq INTEGER PRIMARY KEY AUTOINCREMENT,session TEXT NOT NULL REFERENCES hub_sessions(id),turn TEXT REFERENCES hub_turns(id),attempt TEXT REFERENCES hub_attempts(id),data BLOB NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS hub_events_session ON hub_events(session,seq)`,
		`CREATE INDEX IF NOT EXISTS hub_events_session_activity ON hub_events(session,seq) WHERE ` + strings.ReplaceAll(agentHistoryFilter, "e.data", "data"),
		`CREATE TABLE IF NOT EXISTS hub_navigation_read_origin(id INTEGER PRIMARY KEY CHECK(id=1), seq INTEGER NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_navigation_reply_reads(seq INTEGER PRIMARY KEY REFERENCES hub_events(seq) ON DELETE CASCADE)`,
		`CREATE INDEX IF NOT EXISTS hub_events_turn ON hub_events(turn,seq)`,
		`CREATE TABLE IF NOT EXISTS hub_fallback(session TEXT PRIMARY KEY REFERENCES hub_sessions(id),data BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_handoffs(id TEXT PRIMARY KEY,session TEXT NOT NULL REFERENCES hub_sessions(id),data BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_settings(session TEXT PRIMARY KEY REFERENCES hub_sessions(id),data BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS hub_teams(id TEXT PRIMARY KEY,lead TEXT NOT NULL REFERENCES hub_sessions(id),status TEXT NOT NULL,data BLOB NOT NULL)`,
		`CREATE UNIQUE INDEX IF NOT EXISTS hub_team_active_lead ON hub_teams(lead) WHERE status='active'`,
		`CREATE TABLE IF NOT EXISTS hub_workers(id TEXT PRIMARY KEY,team TEXT NOT NULL REFERENCES hub_teams(id),session TEXT NOT NULL UNIQUE REFERENCES hub_sessions(id),state TEXT NOT NULL,name TEXT NOT NULL,data BLOB NOT NULL,UNIQUE(team,name))`,
		`CREATE TABLE IF NOT EXISTS hub_worker_tasks(seq INTEGER PRIMARY KEY AUTOINCREMENT,id TEXT NOT NULL UNIQUE,team TEXT NOT NULL REFERENCES hub_teams(id),worker TEXT NOT NULL REFERENCES hub_workers(id),status TEXT NOT NULL,turn TEXT UNIQUE REFERENCES hub_turns(id),data BLOB NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS hub_worker_queue ON hub_worker_tasks(worker,status,seq)`,
		`CREATE TABLE IF NOT EXISTS hub_automations(id TEXT PRIMARY KEY,session TEXT NOT NULL REFERENCES hub_sessions(id),enabled INTEGER NOT NULL,next INTEGER NOT NULL,running TEXT NOT NULL,data BLOB NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS hub_automation_due ON hub_automations(enabled,running,next)`,
	}
	for _, statement := range schema {
		if _, err := tx.ExecContext(ctx, statement); err != nil {

			return err
		}
	}
	if version < 2 {
		if _, err := tx.ExecContext(ctx, `CREATE TABLE hub_preferences(id INTEGER PRIMARY KEY CHECK(id=1),revision INTEGER NOT NULL CHECK(revision>0),data BLOB NOT NULL)`); err != nil {

			return err
		}
		data, encodeErr := body(hub.DefaultPreferences())
		if encodeErr != nil {

			return encodeErr
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO hub_preferences(id,revision,data) VALUES(1,1,?)`, data); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=2`); err != nil {

			return err
		}
	}
	if _, err := preferences(ctx, tx); err != nil {

		return err
	}
	if version < 3 {
		for _, statement := range []string{
			`CREATE TABLE hub_connections(id TEXT PRIMARY KEY,revision INTEGER NOT NULL CHECK(revision>0),created INTEGER NOT NULL,data BLOB NOT NULL)`,
			`CREATE TABLE hub_connection_credentials(connection TEXT PRIMARY KEY REFERENCES hub_connections(id),data BLOB NOT NULL)`,
			`PRAGMA user_version=3`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {

				return err
			}
		}
	}
	if _, err := connections(ctx, tx); err != nil {

		return err
	}
	if version < 4 {
		for _, statement := range []string{
			`CREATE TABLE hub_goals(id TEXT PRIMARY KEY,request TEXT NOT NULL UNIQUE,created INTEGER NOT NULL,scope_kind TEXT NOT NULL,workspace TEXT NOT NULL,session TEXT NOT NULL,data BLOB NOT NULL)`,
			`CREATE INDEX hub_goal_scope ON hub_goals(scope_kind,workspace,session,created,id)`,
		} {
			if _, err := tx.ExecContext(ctx, statement); err != nil {

				return err
			}
		}
		if err := modelPreferencesSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=4`); err != nil {

			return err
		}
	}
	if err := validateGoalsSchema(ctx, tx); err != nil {

		return err
	}
	if _, err := modelPreferences(ctx, tx); err != nil {

		return err
	}
	if version < 5 {
		if err := companionSchema(ctx, tx); err != nil {

			return err
		}
		if err := workspaceViewsSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=5`); err != nil {

			return err
		}
	}
	if err := validateCompanionSchema(ctx, tx); err != nil {

		return err
	}
	if err := validateWorkspaceViewsSchema(ctx, tx); err != nil {

		return err
	}
	if version < 6 {
		if err := composerDraftsSchema(ctx, tx); err != nil {

			return err
		}
		if err := composerFilesSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=6`); err != nil {

			return err
		}
	}
	if err := validateComposerDraftsSchema(ctx, tx); err != nil {

		return err
	}
	if err := validateComposerFilesSchema(ctx, tx); err != nil {

		return err
	}
	if version < 7 {
		if err := connectionCreationsSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=7`); err != nil {

			return err
		}
	}
	if err := validateConnectionCreationsSchema(ctx, tx); err != nil {

		return err
	}
	if version < 8 {
		if err := developerWorkspacesSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=8`); err != nil {

			return err
		}
	}
	if err := validateDeveloperWorkspacesSchema(ctx, tx); err != nil {

		return err
	}
	if version < 9 {
		if err := appSettingsSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=9`); err != nil {

			return err
		}
	}
	if version < 10 {
		if err := pendingInputsSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=10`); err != nil {

			return err
		}
	}
	if version < 11 {
		if err := versionLinesSchema(ctx, tx); err != nil {

			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=11`); err != nil {

			return err
		}
	}
	if version < 12 {
		if _, err := tx.ExecContext(ctx, commandSchema); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=12`); err != nil {
			return err
		}
	}
	if version < 13 {
		if err := companionKnowledgeSchema(ctx, tx); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `PRAGMA user_version=13`); err != nil {
			return err
		}
	}
	if err := validateCompanionKnowledgeSchema(ctx, tx); err != nil {
		return err
	}
	if err := companionExperienceSchema(ctx, tx); err != nil {
		return err
	}
	if err := botTriggersSchema(ctx, tx); err != nil {
		return err
	}
	if err := teamMailboxSchema(ctx, tx); err != nil {
		return err
	}
	// The last catalog-test record is derived, non-critical data added without a
	// version bump: older binaries ignore the table, and every existing schema
	// step and failure/downgrade path stays byte-for-byte the same.
	if err := connectionTestsSchema(ctx, tx); err != nil {

		return err
	}
	if err := localEnginesSchema(ctx, tx); err != nil {

		return err
	}
	if err := workspaceFeaturesSchema(ctx, tx); err != nil {

		return err
	}
	if err := lastSessionSchema(ctx, tx); err != nil {

		return err
	}
	// The message index is derived the same way: older binaries ignore it and
	// the resumable backfill covers whatever they commit meanwhile.
	if err := messageSearchSchema(ctx, tx); err != nil {

		return err
	}
	if err := sessionClassificationSchema(ctx, tx); err != nil {
		return err
	}
	if err := validateAppSettingsSchema(ctx, tx); err != nil {

		return err
	}
	return nil
}

func tableExists(ctx context.Context, tx *sql.Tx, name string) (bool, error) {
	var count int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name=?`, name).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// sessionClassificationSchema adds explicit session_kind, owner_module and
// navigation_scope columns to hub_sessions without bumping user_version, and
// backfills legacy rows whenever the corresponding feature tables exist.
func sessionClassificationSchema(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT name FROM pragma_table_info('hub_sessions')`)
	if err != nil {
		return err
	}
	have := make(map[string]bool)
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			break
		}
		have[name] = true
	}
	if err = errors.Join(err, rows.Err(), rows.Close()); err != nil {
		return err
	}
	for _, col := range []struct {
		name string
		ddl  string
	}{
		{"session_kind", `ALTER TABLE hub_sessions ADD COLUMN session_kind TEXT NOT NULL DEFAULT 'chat'`},
		{"owner_module", `ALTER TABLE hub_sessions ADD COLUMN owner_module TEXT NOT NULL DEFAULT 'core'`},
		{"navigation_scope", `ALTER TABLE hub_sessions ADD COLUMN navigation_scope TEXT NOT NULL DEFAULT 'ordinary'`},
	} {
		if !have[col.name] {
			if _, err = tx.ExecContext(ctx, col.ddl); err != nil {
				return err
			}
		}
	}
	if _, err = tx.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS hub_sessions_class ON hub_sessions(owner_module, session_kind, navigation_scope, updated DESC, id DESC)`); err != nil {
		return err
	}
	if exists, err := tableExists(ctx, tx, "hub_workers"); err != nil {
		return err
	} else if exists {
		if _, err = tx.ExecContext(ctx, `UPDATE hub_sessions SET session_kind='worker', owner_module='team', navigation_scope='managed' WHERE id IN (SELECT session FROM hub_workers) AND (session_kind<>'worker' OR owner_module<>'team' OR navigation_scope<>'managed')`); err != nil {
			return err
		}
	}
	if exists, err := tableExists(ctx, tx, "hub_companion_conversations"); err != nil {
		return err
	} else if exists {
		if _, err = tx.ExecContext(ctx, `UPDATE hub_sessions SET session_kind='companion', owner_module='companions', navigation_scope='managed' WHERE id IN (SELECT session FROM hub_companion_conversations) AND (session_kind<>'companion' OR owner_module<>'companions' OR navigation_scope<>'managed')`); err != nil {
			return err
		}
	}
	if exists, err := tableExists(ctx, tx, "hub_conversation_tab_sets"); err != nil {
		return err
	} else if exists {
		if _, err = tx.ExecContext(ctx, `UPDATE hub_sessions SET navigation_scope='workspace' WHERE session_kind='chat' AND owner_module='core' AND navigation_scope='ordinary' AND id IN (SELECT json_extract(tab.value,'$.session_id') FROM hub_conversation_tab_sets ts, json_each(ts.data,'$.tabs') tab WHERE coalesce(json_extract(tab.value,'$.session_id'),'')<>'')`); err != nil {
			return err
		}
	}
	return nil
}
