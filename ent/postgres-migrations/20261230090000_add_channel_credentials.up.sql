-- create "channel_credentials" table
CREATE TABLE "channel_credentials" (
  "id" character varying NOT NULL,
  "channel_id" character varying NOT NULL,
  "name" character varying NOT NULL DEFAULT '',
  "api_key_ciphertext" bytea NULL,
  "api_key_hint" character varying NOT NULL DEFAULT '',
  "enabled" boolean NOT NULL DEFAULT true,
  "position" bigint NOT NULL DEFAULT 0,
  "created_at" timestamptz NOT NULL,
  "updated_at" timestamptz NOT NULL,
  PRIMARY KEY ("channel_id", "id")
);
-- create index "channelcredential_channel_position" to table: "channel_credentials"
CREATE INDEX "channelcredential_channel_position" ON "channel_credentials" ("channel_id", "position");
