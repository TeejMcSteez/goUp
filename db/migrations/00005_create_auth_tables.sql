-- +goose Up
CREATE TABLE users (
    "id" INTEGER PRIMARY KEY AUTOINCREMENT,
    "handle" BLOB NOT NULL UNIQUE, -- random WebAuthn user handle
    "name" TEXT NOT NULL,
    "created_at" INTEGER NOT NULL
);

CREATE TABLE user_credentials (
    "id" BLOB PRIMARY KEY, -- WebAuthn credential ID
    "user_id" INTEGER NOT NULL REFERENCES users(id),
    "data" TEXT NOT NULL -- webauthn.Credential as json
);

CREATE TABLE referrals (
    "token_hash" TEXT PRIMARY KEY, -- sha256 of the token, which is never stored
    "created_by" INTEGER REFERENCES users(id), -- NULL for bootstrap and recovery links
    "created_at" INTEGER NOT NULL,
    "expires_at" INTEGER NOT NULL,
    "used_at" INTEGER
);

-- +goose Down
DROP TABLE referrals;
DROP TABLE user_credentials;
DROP TABLE users;
