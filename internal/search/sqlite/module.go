package sqlite

import (
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/search"
)

// Module provides the index of the memory on the database of the server: the Documents of each
// unit of work, which every domain that writes a record asks for and which wake the embedder;
// Index and Vectors; the Searcher over them, with the Embedder of the server, which Forget drops
// the forgotten records from as a Dropper; and the embedder, search.embed, and the purge of the
// full-text index, search.purge, which the runner of internal/jobs runs. The Searcher is provided
// here rather than by internal/search, which internal/knowledge imports and which would import it
// back to name its Dropper.
var Module = fx.Module("search.sqlite",
	fx.Provide(BindDocuments, NewIndex, NewVectors, search.NewSearcher),
	fx.Provide(knowledge.AsDropper(func(s search.Searcher) search.Searcher { return s })),
	fx.Provide(jobs.AsWork(search.NewEmbedWork), jobs.AsWork(search.NewPurgeWork)),
)
