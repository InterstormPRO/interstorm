@admin @knowledge
Feature: Workspace knowledge bases

  The knowledge base section of the Settings page (Admin > Settings > Knowledge
  bases, route /admin/settings?section=knowledge) holds the workspace's shared
  document library for retrieval-augmented agents. A base is a folder of
  documents plus the chunking applied to everything uploaded into it; agents
  are bound to bases on their own settings tab, not here. Writes take the
  global "settings:write" permission, so the section sits next to Branding and
  Embeddings under "Workspace".

  A base is created from a dialog with a name, an optional description, and a
  chunk size/overlap pair (chunk size 100-4000 tokens, overlap strictly
  smaller). Ingestion happens asynchronously: an uploaded document is queued,
  processed, and ends up either "Ready" with a chunk count or "Failed" with an
  error, and the table polls only while something is in flight. Re-process
  applies the base's current chunking to an existing document; deleting a base
  removes its documents and chunks and unbinds every agent that used it.

  A base can also hold web pages, added by URL: the server fetches the page,
  keeps its readable text and re-reads it periodically, and a page it cannot
  fetch is reported in the dialog instead of being queued. A base can mirror
  one project's documents — edits are re-indexed within a minute and deleted
  documents disappear — and the reconcile report below the bases shows what
  the last pass removed from the knowledge database after its owner was
  deleted in the main one.

  The scenarios below clean up the bases they create (names prefixed
  "E2E_KB_") and stub the documents endpoint where the answer must not depend
  on the ingestion worker or on an embedding provider being configured.

  @authenticated
  Rule: The knowledge section lives in Workspace Settings

    Background:
      Given the user already has a stored authenticated session

    Scenario: The knowledge section is reachable from the Settings sidebar
      When the user opens the "Knowledge bases" section of the Settings page
      Then the "Knowledge bases" heading should be displayed
      And the "New base" button should be displayed

    Scenario: A workspace with no bases shows an empty state
      Given the workspace has no knowledge bases
      When the user opens the "Knowledge bases" section of the Settings page
      Then the empty state "No knowledge bases yet" should be displayed
      And the document upload hint should not be displayed

  @authenticated
  Rule: Creating a knowledge base

    Background:
      Given the user already has a stored authenticated session
      And the workspace has no knowledge base whose name starts with "E2E_KB_"
      And the user has opened the "Knowledge bases" section of the Settings page

    Scenario: The create dialog opens with the default chunking
      When the user clicks "New base"
      Then the "New knowledge base" dialog should be displayed
      And the name field should be empty
      And the chunk size should be 800 and the overlap 150
      And the "Create base" button should be disabled

    Scenario: A name is required before the base can be created
      Given the user has opened the "New knowledge base" dialog
      When the user types only whitespace into the name field
      Then the "Create base" button should be disabled
      When the user types a real name into the name field
      Then the "Create base" button should be enabled

    Scenario: Creating a base sends its name, description and chunking
      Given the user has opened the "New knowledge base" dialog
      When the user fills in a name, a description and a chunk size of 1200 with an overlap of 200
      And the user clicks "Create base"
      Then a POST request should be sent to "/api/v1/knowledge-bases" with that name, description, 1200 and 200
      And a "Knowledge base saved successfully" confirmation should appear
      And the new base should be listed in the section
      And the knowledge base list endpoint should return the new base

    Scenario: A duplicate name is rejected
      Given a knowledge base named "E2E_KB_DUPLICATE" already exists
      And the user has opened the "New knowledge base" dialog
      When the user types the same name into the name field
      And the user clicks "Create base"
      Then the dialog should display "A knowledge base with this name already exists."
      And the dialog should stay open

  @authenticated
  Rule: Chunking belongs to the base

    Background:
      Given the user already has a stored authenticated session
      And a knowledge base exists with a chunk size of 800 and an overlap of 150
      And the user has opened the "Knowledge bases" section of the Settings page

    Scenario: The base header states its chunking
      Then the section should display "Chunks of 800 tokens, 150 tokens of overlap."
      And the note about re-processing existing documents should be displayed

    Scenario: Editing the chunking persists it
      When the user clicks "Edit base"
      And the user sets the chunk size to 1200 and the overlap to 200
      And the user clicks "Save"
      Then a PATCH request should be sent to the base with 1200 and 200
      And the section should display "Chunks of 1200 tokens, 200 tokens of overlap."
      And the knowledge base list endpoint should report a chunk size of 1200

    Scenario: An overlap that is not smaller than the chunk size is rejected
      When the user clicks "Edit base"
      And the user sets the overlap to the chunk size
      Then the "Save" button should be disabled

  @authenticated
  Rule: Deleting a knowledge base

    Background:
      Given the user already has a stored authenticated session
      And a knowledge base exists
      And the user has opened the "Knowledge bases" section of the Settings page

    Scenario: Deleting asks for confirmation first
      When the user clicks "Delete base"
      Then the "Delete knowledge base?" dialog should be displayed
      And the dialog should warn that every bound agent loses access

    Scenario: Confirming the dialog deletes the base
      Given the user has opened the "Delete knowledge base?" dialog
      When the user confirms the deletion
      Then a DELETE request should be sent for the base
      And the base should no longer be listed
      And the knowledge base list endpoint should no longer return it

  @authenticated
  Rule: Documents of a base

    Background:
      Given the user already has a stored authenticated session
      And a knowledge base exists
      And the user has opened the "Knowledge bases" section of the Settings page

    Scenario: The documents table renders every ingestion status
      Given the base has documents in the queued, processing, ready and failed states
      Then the table should show "Queued", "Processing", "Ready" and "Failed" badges
      And the failed document should display its error
      And only the ready document should display a chunk count

    Scenario: Uploading a file posts it to the base
      Given the base has no documents
      When the user uploads a text file through the upload control
      Then a POST multipart request should be sent to the base's documents endpoint
      And the uploaded document should be listed
      And no failure notice should appear

    Scenario: Uploading a file the base already holds is reported, not repeated
      When the user uploads a text file that the base already holds
      Then the notice "is already in this base" should be displayed

    Scenario: Re-processing a document queues it again
      Given the base has a ready document
      When the user clicks "Re-process"
      Then a POST request should be sent to the document's reprocess endpoint

    Scenario: Deleting a document asks for confirmation
      Given the base has a ready document
      When the user clicks "Delete document"
      Then the "Delete document?" dialog should be displayed
      When the user confirms the deletion
      Then a DELETE request should be sent for the document

  @authenticated
  Rule: Web pages, the project mirror and the reconcile report

    Background:
      Given the user already has a stored authenticated session
      And a knowledge base exists
      And the user has opened the "Knowledge bases" section of the Settings page

    Scenario: Adding a web page sends its URL and marks its source type
      When the user adds the web page "https://example.com/guide" through the "Add web page" dialog
      Then a POST request should be sent to the base's sources endpoint with that URL
      And the dialog should close
      And the document should be listed with a "Web page" badge and a link to the page

    Scenario: A page the server cannot fetch keeps the dialog open
      When the user adds a web page the server reports as unreachable
      Then the dialog should display the unreachable-page message
      And the dialog should stay open

    Scenario: The project mirror is saved explicitly
      Given the workspace offers a project to mirror
      When the user chooses that project and turns on the project mirror
      And the user clicks "Save"
      Then a PUT request should be sent to the base's sync endpoint with that project and the mirror on

    Scenario: The reconcile report shows the last pass and can run one now
      Given the last reconcile pass removed 1 orphan binding, 2 orphan documents and 1 stale base link
      Then the reconcile report should display those counts
      When the user clicks "Run now"
      Then a POST request should be sent to the reconcile endpoint
      And the report should display the new pass's counts
