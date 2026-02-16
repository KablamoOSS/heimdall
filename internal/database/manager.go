package database

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	"github.com/kablamo/heimdall/internal/config"
)

const (
	defaultMaxOpenConns    = 5
	defaultMaxIdleConns    = 2
	defaultConnMaxLifetime = 5 * time.Minute
)

// ManagedDB wraps a *sql.DB with its configuration and dialect.
type ManagedDB struct {
	DB      *sql.DB
	Config  config.DatabaseConfig
	Dialect Dialect
}

// Manager holds all database connections keyed by their config ID.
type Manager struct {
	databases map[string]*ManagedDB
}

// NewManager creates connections for every database in the config.
func NewManager(cfg *config.Config) (*Manager, error) {
	m := &Manager{
		databases: make(map[string]*ManagedDB, len(cfg.Databases)),
	}

	for _, dbCfg := range cfg.Databases {
		dialect, err := GetDialect(dbCfg.Type)
		if err != nil {
			return nil, fmt.Errorf("database %q: %w", dbCfg.ID, err)
		}

		dsn, err := dialect.NormalizeDSN(dbCfg.DSN)
		if err != nil {
			return nil, fmt.Errorf("database %q: %w", dbCfg.ID, err)
		}

		db, err := sql.Open(dialect.DriverName(), dsn)
		if err != nil {
			return nil, fmt.Errorf("database %q: failed to open: %w", dbCfg.ID, err)
		}

		db.SetMaxOpenConns(defaultMaxOpenConns)
		db.SetMaxIdleConns(defaultMaxIdleConns)
		db.SetConnMaxLifetime(defaultConnMaxLifetime)

		m.databases[dbCfg.ID] = &ManagedDB{
			DB:      db,
			Config:  dbCfg,
			Dialect: dialect,
		}
	}

	return m, nil
}

// Get returns the ManagedDB for the given database ID.
func (m *Manager) Get(id string) (*ManagedDB, error) {
	mdb, ok := m.databases[id]
	if !ok {
		return nil, fmt.Errorf("database %q not found", id)
	}
	return mdb, nil
}

// All returns all managed databases.
func (m *Manager) All() map[string]*ManagedDB {
	return m.databases
}

// Ping verifies connectivity to the database identified by id.
func (m *Manager) Ping(ctx context.Context, id string) error {
	mdb, err := m.Get(id)
	if err != nil {
		return err
	}
	return mdb.DB.PingContext(ctx)
}

// InitReadOnly sets read-only session mode on all databases whose config
// is read-only (allowed_operations: [SELECT]). This is a best-effort,
// defense-in-depth measure — with database/sql pooling, session state
// may not stick to all pooled connections. The operation enforcer is the
// primary gate.
func (m *Manager) InitReadOnly(ctx context.Context) {
	for id, mdb := range m.databases {
		if !mdb.Config.IsReadOnly() {
			continue
		}

		readOnlySQL := mdb.Dialect.ReadOnlySessionSQL()
		if readOnlySQL == "" {
			slog.Warn("read-only session enforcement not available for dialect",
				"db", id, "driver", mdb.Dialect.DriverName(),
			)
			continue
		}

		if _, err := mdb.DB.ExecContext(ctx, readOnlySQL); err != nil {
			slog.Warn("failed to set read-only session",
				"db", id, "err", err,
			)
		}
	}
}

// Close closes all managed database connections.
func (m *Manager) Close() error {
	var firstErr error
	for id, mdb := range m.databases {
		if err := mdb.DB.Close(); err != nil && firstErr == nil {
			firstErr = fmt.Errorf("database %q: %w", id, err)
		}
	}
	return firstErr
}
