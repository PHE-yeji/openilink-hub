-- +goose Up
ALTER TABLE app_installations ADD COLUMN tools_override BOOLEAN NOT NULL DEFAULT FALSE;

-- Legacy empty arrays were the install default, so retain shared-tool fallback.
-- Only existing non-empty arrays can be identified as explicit registrations.
UPDATE app_installations SET tools_override = TRUE
WHERE json_type(tools) = 'array' AND json_array_length(tools) > 0;

-- +goose Down
ALTER TABLE app_installations DROP COLUMN tools_override;
