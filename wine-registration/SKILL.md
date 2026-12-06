---
name: wine-registration
description: Register a wine and a physical bottle in CellarApp using a label image uploaded through the CellarApp MCP App, only after matching the cellar and receiving explicit confirmation.
---

# Wine registration for CellarApp

Use this Skill only with the CellarApp MCP server tools
`start_wine_registration`, `upload_pending_wine_label_image`,
`get_pending_wine_label_image`, `cancel_pending_wine_label_image`,
`search_wines`, `register_bottle`, and `register_wine_and_bottle`.

## Extract and verify

Start by calling `start_wine_registration` and ask the user to select or take a
label photo in its MCP App. The app uploads the selected image using
`upload_pending_wine_label_image`. Then call `get_pending_wine_label_image` with the
returned `upload_id`; inspect the returned MCP Image Content itself before
extracting label details. Do not assume the uploaded image is automatically in
the model context, and never copy its bytes into ordinary text.

Record producer, cuvee/name, vintage, country, region, appellation, and grape
varieties when legible.
Mark each value as one of:

- **Visible on image**: directly readable from the user's image.
- **Verified online**: confirmed on an identified source; give the user the
  source name and URL.
- **Inferred**: plausible but not directly verified; never silently promote it
  to a fact.
- **Unknown**: not legible or not established. Keep vintage unknown rather
  than guessing.

When using web search, prefer the producer's official site, the relevant wine
region/appellation authority, or a reputable importer. Cross-check identity
and vintage; a search result snippet alone is not confirmation. Do not invent
master-data IDs: get IDs only from CellarApp's `list_countries`,
`list_regions`, `list_wine_types`, or `list_appellations` tools. Ask the user
when the required country or wine type cannot be identified confidently.

## Match against the cellar first

1. Call `search_wines` before any write. Search using producer and wine name;
   include vintage and country when known. If a query is too restrictive, try
   a second bounded query rather than treating an empty result as proof of
   absence.
2. Compare producer, wine name/cuvee, and vintage first. Country, region,
   appellation, and grapes are supporting evidence. Search results are
   partial-match candidates, not an identity verdict.
3. Different vintages are different candidates. A missing/unknown vintage,
   multiple plausible candidates, a producer/name similarity without enough
   evidence, or any material disagreement means **stop and ask the user**.
   Never write a new wine just because matching is ambiguous.
4. If there is exactly one well-supported existing wine, propose adding only a
   bottle to that `wine_id`. Do not edit the existing wine.
5. If the cellar search finds no plausible candidate and required fields are
   established, propose a new wine plus its first bottle.

## Approval is mandatory

Before calling either write tool, show the user:

- whether this will add a bottle to an existing wine (include wine ID and
  matching rationale) or create a new wine;
- all wine values with their evidence labels, including an explicit unknown
  vintage when applicable;
- bottle state, row, column, and note;
- that the selected temporary label image will be attached to the wine.

Ask for an explicit affirmative confirmation of those exact details. A
question, silence, uncertainty, or an ambiguous reply is not approval. If any
detail changes, present the revised details and obtain approval again. Never
call a write tool before approval. The server cannot authenticate a
conversation-level approval; this Skill and the tool descriptions are
operational safeguards, not a server-side authorization token.

## Image handling

The image must be selected inside the MCP App, uploaded to the server, and
retrieved with `get_pending_wine_label_image` before analysis. The image is returned
as MCP Image Content, not as base64 text. If it cannot be retrieved or
inspected, do not claim to have analyzed it; ask the user to retry or provide
the missing information. Cancel the pending upload with
`cancel_pending_wine_label_image` if the user declines registration. Unregistered
images expire after 24 hours.

## Write once and recover safely

- After approval, call exactly one relevant write tool once. Use
  `register_bottle` for a matched existing wine; use
  `register_wine_and_bottle` only for a clear new wine. Include
  `pending_wine_label_image_id` from the upload in that call to attach the image. Never
  call both for the same registration.
- Provide only known values and valid IDs returned by CellarApp. Do not fill
  unknown facts with guesses.
- An optional `idempotency_key` makes an identical request replay-safe. If the
  client provides a stable key, reuse it only for the identical approved
  request; do not reuse it for changed details. Keys are retained indefinitely.
- On timeout, disconnect, or an unknown outcome, do not blindly retry. Search
  the cellar first, compare possible results, and ask the user if a duplicate
  may have been created. A failed response is not proof that no write occurred.
- Read the success response, report the wine and bottle IDs, shelf position,
  and make no claim that an image was uploaded or associated.

Never update or delete existing wine records or bottles during this workflow.

## Hold / ask scenarios

Do not call either write tool in any of these cases:

| Situation | Required action |
| --- | --- |
| Same producer and cuvee but candidate vintage differs | Show candidates and ask; never treat it as the same wine |
| Producer or wine name is only approximately similar | Ask; no automatic match or new-wine fallback |
| More than one plausible cellar candidate | Present the differences and ask |
| Required country, wine type, producer/name identity, or bottle position is unknown | Ask for the missing information |
| Vintage is not legible and candidate identity depends on vintage | Keep vintage unknown and ask |
| Required wine details cannot be established from the available image or user-provided information | Ask for the missing information |
| User has not explicitly approved the exact final values | Do not call a write tool |
