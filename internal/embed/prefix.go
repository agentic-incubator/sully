package embed

import "strings"

// Some embedding models only work well when each text starts with a short label saying whether it is a
// document or a search query. The table below holds the labels each model's own card asks for. A model
// that is not listed gets none. Servers are assumed not to add them, so sully does.
//
// Vectors made with different labels (or models) cannot be compared: after changing the embedding model
// everything is embedded again. The index remembers how its vectors were made (see scheme.go), and the
// Indexer drops them when the model, the size or the labels change. Raise PrefixVersion when a label
// below changes: that is what tells an existing index its vectors are of the old kind.
type prefixScheme struct {
	name     string // recorded by callers that want to say how a vector was made
	match    string // part of the model name, lowercase
	document func(subject, body string) string
	query    func(q string) string
}

// Order matters: the first match wins.
var prefixSchemes = []prefixScheme{
	{
		// UNVERIFIED: embeddinggemma-2 uses "lightweight text instruction prefixes" whose exact wording
		// was not confirmed, so it gets none here instead of silently inheriting version 1's.
		name: "none", match: "embeddinggemma-2",
		document: plainDocument, query: plainQuery,
	},
	{
		// https://huggingface.co/google/embeddinggemma-300m : a real title in the document prompt helps,
		// and a mail's subject is one.
		name: "embeddinggemma", match: "embeddinggemma",
		document: func(subject, body string) string {
			title, text := subject, body
			if title == "" {
				title = "none"
			}
			if text == "" {
				text = subject
			}
			return "title: " + title + " | text: " + text
		},
		query: func(q string) string { return "task: search result | query: " + q },
	},
	{
		// https://huggingface.co/nomic-ai/nomic-embed-text-v1.5 (v2 uses the same two labels).
		name: "nomic", match: "nomic-embed-text",
		document: func(subject, body string) string { return "search_document: " + plainDocument(subject, body) },
		query:    func(q string) string { return "search_query: " + q },
	},
	{
		// https://huggingface.co/Qwen/Qwen3-Embedding-0.6B : an instruction on the query side only.
		name: "qwen3", match: "qwen3-embedding",
		document: plainDocument,
		query: func(q string) string {
			return "Instruct: Given a search query, retrieve the emails that answer it\nQuery:" + q
		},
	},
	{
		// https://huggingface.co/mixedbread-ai/mxbai-embed-large-v1 : a label on the query side only.
		name: "mxbai", match: "mxbai-embed-large",
		document: plainDocument,
		query:    func(q string) string { return "Represent this sentence for searching relevant passages: " + q },
	},
}

func plainDocument(subject, body string) string {
	switch {
	case subject == "":
		return body
	case body == "":
		return subject
	}
	return subject + "\n\n" + body
}

func plainQuery(q string) string { return q }

func schemeFor(model string) prefixScheme {
	m := strings.ToLower(strings.TrimSpace(model))
	for _, s := range prefixSchemes {
		if strings.Contains(m, s.match) {
			return s
		}
	}
	return prefixScheme{name: "none", document: plainDocument, query: plainQuery}
}

// DocumentText builds the text to embed for one message: its subject, then its body, with the label
// the model wants in front. An empty body gives the subject alone.
func DocumentText(model, subject, body string) string {
	return schemeFor(model).document(strings.TrimSpace(subject), strings.TrimSpace(body))
}

// QueryText builds the text to embed for a search query, with the label the model wants in front.
func QueryText(model, q string) string {
	return schemeFor(model).query(strings.TrimSpace(q))
}

// PrefixScheme names the labels used for a model ("nomic", "embeddinggemma", "qwen3", "mxbai" or
// "none"), for callers that record how an index was built.
func PrefixScheme(model string) string { return schemeFor(model).name }
