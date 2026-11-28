-- +goose Up
ALTER TABLE app_installations ADD COLUMN tools_override BOOLEAN NOT NULL DEFAULT FALSE;

-- Legacy empty arrays were the install default, so retain shared-tool fallback.
-- Only existing non-empty arrays can be identified as explicit registrations.
UPDATE app_installations SET tools_override = TRUE
WHERE CASE WHEN jsonb_typeof(tools) = 'array' THEN jsonb_array_length(tools) > 0 ELSE FALSE END;

-- +goose Down
ALTER TABLE app_installations DROP COLUMN tools_override;
