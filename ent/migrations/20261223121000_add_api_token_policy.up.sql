ALTER TABLE `api_tokens` ADD COLUMN `allowed_models` json NULL;
ALTER TABLE `api_tokens` ADD COLUMN `rpm_limit` integer NOT NULL DEFAULT 0;
