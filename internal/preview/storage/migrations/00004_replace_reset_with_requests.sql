-- +goose Up
ALTER TABLE previews ADD COLUMN requested TEXT NOT NULL DEFAULT '';
-- A reset that was still waiting becomes the deletion that replaces it.
UPDATE previews SET requested = 'delete' WHERE reset_requested <> 0;
ALTER TABLE previews DROP COLUMN reset_requested;
