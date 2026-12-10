package monitor

import (
	"database/sql"
	"slices"

	"goUp/config"
	"goUp/store"
	"goUp/types"
)

// GetLiveData builds the websocket broadcast from the same reads backing
// /api, /api/status and /api/tls, so the frontend can write each field
// straight into its query cache in place of refetching those endpoints.
func GetLiveData(db *sql.DB, cfg *config.Config) (*types.ServiceResponse, error) {
	services, err := store.GetRecentData(db, cfg)
	if err != nil {
		return nil, err
	}
	// Check flags Error on the slice it's given; clone so services keeps
	// the stored values exactly as /api returns them.
	down, err := Check(cfg, slices.Clone(services))
	if err != nil {
		return nil, err
	}
	tls, err := store.GetExpiredTls(db)
	if err != nil {
		return nil, err
	}
	return &types.ServiceResponse{AllServices: services, DownServices: down, TlsData: tls}, nil
}
