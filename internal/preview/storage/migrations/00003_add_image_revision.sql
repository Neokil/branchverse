-- +goose Up
ALTER TABLE previews ADD COLUMN image_revision TEXT NOT NULL DEFAULT '';
