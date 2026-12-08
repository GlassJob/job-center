package bootstrap

import (
	"context"
	"log/slog"

	"github.com/GlassJob/job-center/internal/model"
	"github.com/GlassJob/job-center/internal/pkg/auth"
	"github.com/GlassJob/job-center/internal/pkg/idgen"
	"github.com/GlassJob/job-center/internal/repository/mysql"
)

// Result 为 EnsureAdminClient 的结果；Created 时 Secret 为明文（仅供调用方打印到终端，勿写应用日志）。
type Result struct {
	ClientID string
	Secret   string
	Created  bool
}

// EnsureAdminClient 在库中无 client 且配置了 bootstrap secret 时创建首个管理端 client。
// 明文 secret 不写日志。
func EnsureAdminClient(ctx context.Context, store *mysql.Store, pepper, secret, name string, log *slog.Logger) (Result, error) {
	var out Result
	n, err := store.CountClients(ctx)
	if err != nil {
		return out, err
	}
	if n > 0 {
		return out, nil
	}
	if secret == "" {
		log.Warn("no admin clients; set security.bootstrap_client_secret (or run: job-center gen-secret / install.sh) then restart")
		return out, nil
	}
	if name == "" {
		name = "bootstrap"
	}
	enc, err := auth.EncryptSecret(pepper, secret)
	if err != nil {
		return out, err
	}
	id := idgen.New()
	c := &model.Client{
		ID:         id,
		Name:       name,
		SecretHash: auth.HashSecret(pepper, secret),
		SecretEnc:  enc,
		HashAlgo:   auth.HashAlgo,
		SecretHint: auth.SecretHint(secret),
		Status:     model.ClientStatusActive,
		Scopes:     []string{"*"},
		CreatedBy:  "bootstrap",
	}
	if err := store.CreateClient(ctx, c); err != nil {
		return out, err
	}
	log.Info("bootstrap admin client created",
		"client_id", id,
		"name", name,
		"secret_hint", c.SecretHint,
		"scopes", "*",
	)
	out.ClientID = id
	out.Secret = secret
	out.Created = true
	return out, nil
}
