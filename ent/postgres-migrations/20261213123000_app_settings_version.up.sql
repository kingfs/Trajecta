ALTER TABLE "app_settings" ADD COLUMN IF NOT EXISTS "version" integer NOT NULL DEFAULT 0;
