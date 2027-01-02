# Visoto handbook for AI models

One section per topic, read by the `visoto_help` tool. State only what the
site does; say what it cannot do where users tend to expect it.

## [overview] What Visoto is, and finding your way around
Visoto turns RDF / linked data from public SPARQL endpoints into readable pages. Data is queried live and never stored; browsing is read-only and free, without an account.
- Topbar: search box, data source menu (switch endpoint, named graphs, upload, monitoring), Otto (the AI assistant), Help, user settings (language, dark mode).
- Left sidebar: menu of common classes and "My Links" (bookmarks; drag a link there. They stay in this browser and do not appear on another device).
- Theme pages on LINDAS group data by subject: /environment.html /mobility.html /health.html /agriculture.html /energy.html /media.html /statistics.html /government.html /culture.html /politics.html
- Other pages: [classes](/classes.html), [properties](/properties.html), [named graphs](/namedGraphs.html), [monitoring](/monitoring), [What's New](/whatsnew.html), [About](/about.html), [API](/apiDocs.html).
- Interface languages: German, French, Italian, Romansh, English.
- Problems or ideas: Help menu → Send feedback (opens a public GitHub issue).

## [search] Searching
- Type in the topbar (shortcut "/"): labels and classes are suggested as you type; Enter runs a full search.
- Paste a full IRI or a CURIE (schema:Person) to open that resource directly.
- The [search page](/search) narrows by RDF class and property and sets the number of results. On LINDAS it accepts Lucene syntax: wildcards (Gemeind*), AND/OR, "exact phrase".

## [pages] Resource pages and views
Every IRI has a page: /resource?iri=<IRI>&endpoint=<slug>. Buttons in the page header switch the view:
- Page: formatted overview made for the class (e.g. municipality, cube, person).
- Data: all triples, including incoming links.
- Graph: interactive diagram of the connections.
- Schema: a UML-like diagram derived from the data.
- Map: when the resource has a geometry.
The menu next to the IRI copies the full or short IRI and lists the named graphs holding the resource. Links are shareable: endpoint and view are in the URL.
A class page (e.g. /resource?iri=schema:Person) lists the instances of that class.

## [tables] Tables, filters and exports
- Every column can be sorted and filtered (search a value, Select all); instance tables on class pages have faceted search: add any property as a filter.
- The table menu downloads CSV, JSON or Excel: the rows loaded into the table, at most 20,000. Very large classes have more, so filter first or use a SPARQL query for the rest. It also shows the SPARQL query behind the table.
- Very large classes load a working set of at most 20,000 rows; filter to reach the rest.

## [graph] Graph view: arrange, save, share, export
- Drag a node to pin it; the Layout menu arranges as Network, Tree or Radial. The + button adds resources by label or IRI. Click a node to follow its connections. Expand by property works on several selected nodes at once.
- Your arrangement is saved automatically in this browser. "Save as…" keeps named diagrams under "My diagrams", in this browser only.
- To share a diagram: "Download file" writes a .visoto-graph.json file; send it, and the other person opens it with "Open file…" in the graph view. The page link alone shares the resource, not your arrangement.
- Export: Turtle (RDF), SVG, PNG, or print.
- Undo/redo, "Reset diagram" and a List view (tables instead of a canvas) are in the toolbar and its ⋮ menu.
- Full guide: [Working with graphs](/graph-help.html)

## [cubes] Statistical data (cubes)
Cubes (cube.link) hold tables of observations: each has dimensions (year, canton, category) and measures. A cube's page in Visoto shows its dimensions and its observations as a table with one column per dimension, which can be filtered and downloaded. For charts, use visualize.admin.ch; Visoto itself draws none.

## [endpoints] Data sources
The data source menu in the topbar switches the SPARQL endpoint; search, pages and Otto then use that source. LINDAS is the linked data service of the Swiss federal administration; prod, int and test are its environments. The ?endpoint= part of the URL keeps the source when a link is shared. [Monitoring](/monitoring) shows whether endpoints respond.

## [upload] Uploading your own data
Data source menu → Upload data: a file (.ttl .nt .nq .trig .rdf .jsonld), a URL, or a listed ontology goes into a named graph. Works only on endpoints that are writable in this installation; public sources such as LINDAS are read-only here.

## [sparql] SPARQL and the API
Every table and metric can show its SPARQL query and open it on the endpoint. Visoto has no general SPARQL editor of its own. Its HTTP API is documented at [API](/apiDocs.html).

## [mcp] Using Visoto from your own AI (Claude, ChatGPT, …)
Visoto is an MCP server (streamable HTTP, read-only, no key needed). Its address is this site's address plus /mcp. In Claude: Customize → Connectors → + Add → Add custom connector, paste the address. ChatGPT and most other services need a paid plan for custom connectors. Step-by-step instructions per assistant and the address to copy: [Connect your AI](/connectmcp.html).

## [otto] Otto, the built-in assistant
Otto answers questions about the data of the selected source and about using Visoto, on every page. It searches the data live and links what it finds. The model picker (when more than one model is available) trades speed for thoroughness: larger models take more steps on hard questions. Conversations stay in this browser; the trash icon clears them. Questions and the data found are sent to the provider of the chosen model. Otto can be wrong: follow the links to check.
