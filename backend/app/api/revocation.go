package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/sysadminsmedia/homebox/backend/internal/core/services"
	"github.com/sysadminsmedia/homebox/backend/internal/data/revocations"
	"github.com/sysadminsmedia/homebox/backend/internal/sys/config"
)

func setupMembershipRevocations(cfg config.CloudConfig, groups *services.GroupService) (func(), error) {
	conn, err := pgx.ParseConfig(cfg.RevocationJournalURL)
	if err != nil {
		return nil, errors.New("invalid membership revocation journal connection settings")
	}
	conn.ConnectTimeout = 5 * time.Second
	db := stdlib.OpenDB(*conn)
	closeJournal := func() { _ = db.Close() }

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	journal, err := revocations.Claim(ctx, db, cfg.RevocationWriterGeneration)
	if err == nil {
		err = groups.StartMembershipRevocations(ctx, journal)
	}
	if err != nil {
		closeJournal()
		return nil, fmt.Errorf("start membership revocation journal: %w", err)
	}
	return closeJournal, nil
}
