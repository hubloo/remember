-- The vectors of the documents, for the semantic search: one per document and model, the
-- little-endian float32 values of a BLOB, with the name of the model that made it, so that a vector
-- of another model is never compared. A vector belongs to the person of its document, which it
-- holds too, so that every query of the vectors is scoped to the person; it goes with either.
CREATE TABLE vectors (
  document_id INTEGER NOT NULL REFERENCES documents (id) ON DELETE CASCADE,
  person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
  model TEXT NOT NULL,
  vector BLOB NOT NULL,
  PRIMARY KEY (document_id, model)
) STRICT;

-- The vector search loads the vectors of a person and of a model.
CREATE INDEX vectors_by_person ON vectors (person_id, model);

-- A document whose text changes loses its vectors, which the embedder makes again from the new
-- text: a vector never stands for a text its document no longer holds.
CREATE TRIGGER vectors_after_text_update AFTER UPDATE OF text ON documents
WHEN old.text IS NOT new.text BEGIN
  DELETE FROM vectors WHERE document_id = new.id;
END;
