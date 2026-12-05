-- An access token may be given the scope charges:place: it sets the place of a charge by
-- hand, and gives it back to its position.
ALTER TABLE api_tokens
  DROP CONSTRAINT api_tokens_scopes_check,
  ADD CONSTRAINT api_tokens_scopes_check CHECK (scopes <@ ARRAY['trips:mark', 'notifications', 'charges:place']);
