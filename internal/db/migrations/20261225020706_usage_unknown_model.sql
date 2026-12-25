-- SPDX-License-Identifier: Elastic-2.0
-- An empty model means that the program of the run named none and the run
-- started without a chosen one. Its tokens are stored all the same.
-- +goose Up
ALTER TABLE usage_events DROP CONSTRAINT usage_events_model_check;

-- +goose Down
-- The old check cannot hold a request without a model. The sums at the run stay.
DELETE FROM usage_events WHERE model = '';
ALTER TABLE usage_events ADD CONSTRAINT usage_events_model_check CHECK (model <> '');
