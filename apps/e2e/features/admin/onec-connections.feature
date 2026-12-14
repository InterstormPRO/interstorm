@admin @onec
Feature: Workspace 1C connections

  The 1C part of the data-connector section of the Settings page (Admin >
  Settings > Databases, route /admin/settings?section=connections) holds the
  workspace's read-only 1C publications. A publication is a URL (the folder
  OData answers $metadata in), an infobase label and a login; agents are bound
  to publications on their own Knowledge tab, not here. Writes take the global
  "settings:write" permission, exactly like the SQL connections next to them.

  Read-only is not a switch: the connector has no write path at all and only
  ever issues OData GET requests, so the form shows the checkbox ticked and
  disabled, and the section says so. "Test" reads the publication's $metadata
  and reports how many entity sets it listed, with a short sample of their
  names, or 1C's own error message instead of a generic failure.

  The password is never returned by the API. On an edit an empty password field
  keeps the stored one, and only a typed value replaces it. The infobase label
  is optional and never sent to 1C — it exists for people reading the list.

  A publication cannot be seen by an agent that is not bound to it, even when
  the agent knows its name: the binding on the agent is the whole authorization
  story, exactly as it is for a database connection or a knowledge base.

  The scenarios below clean up the publications and projects they create
  (names prefixed "E2E_ONEC_") and stub the test endpoint, so no scenario
  depends on a reachable 1C publication being configured.

  @authenticated
  Rule: The 1C section lives in Workspace Settings

    Background:
      Given the user already has a stored authenticated session

    Scenario: The 1C publications block sits under the database connections
      When the user opens the "Databases" section of the Settings page
      Then the "1C publications (OData)" heading should be displayed
      And the "New 1C connection" button should be displayed

    Scenario: A workspace with no 1C connections shows an empty state
      When the workspace has no 1C publications
      And the user opens the "Databases" section of the Settings page
      Then the "No 1C publications yet" empty state should be displayed

  Rule: Creating a 1C connection

    Scenario: The form has to be filled in before the publication can be created
      When the user opens the "New 1C connection" dialog
      Then the "Create 1C connection" button should be disabled
      When the user fills in the name but nothing else
      Then the "Create 1C connection" button should still be disabled
      When the user fills in the publication URL and the user
      Then the "Create 1C connection" button should be enabled

    Scenario: A URL that is not http(s) is refused with an explanation
      When the user opens the "New 1C connection" dialog
      And the user types "not-a-url" as the publication URL
      Then the URL is refused with an explanation

    Scenario: Read-only is shown ticked and cannot be switched off
      When the user opens the "New 1C connection" dialog
      Then the "Read-only" checkbox should be ticked and disabled

    Scenario: Saving the form stores the publication and lists it
      When the user opens the "New 1C connection" dialog
      And the user fills in the name, the URL, the infobase and the user
      And the user saves the form
      Then the publication is listed with its URL and the read-only badge
      And the API stores it with the password

    Scenario: A name already taken is reported in the dialog
      Given a 1C publication already exists with that name
      When the user opens the "New 1C connection" dialog and submits the same name
      Then the dialog says another connection already uses this name

  Rule: Testing and deleting a publication

    Scenario: A successful test names the entity sets 1C answered with
      When the publication answers with four entity sets
      And the user clicks "Test" on the publication
      Then the row says 1C answered in so many milliseconds with four entities

    Scenario: A refused test shows 1C's own message
      When the publication refuses the connection
      And the user clicks "Test" on the publication
      Then the row says 1C did not answer and shows the message

    Scenario: Deleting a publication removes it from the list
      When the user clicks "Delete 1C connection" on the publication
      And confirms the deletion
      Then the publication is gone from the list and from the API

  Rule: An agent is bound to a publication on its Knowledge tab

    Scenario: The 1C block sits under the databases
      When the user opens the Knowledge tab of an agent
      Then the "1C publications" heading should be displayed
      And the "Manage 1C connections" link should lead to the connections section

    Scenario: Checking a publication binds it to the agent
      When the user checks the publication on the Knowledge tab
      Then the API lists it among the agent's 1C bindings

    Scenario: An agent bound through the API shows the publication ticked
      Given the publication is bound to the agent through the API
      When the user opens the Knowledge tab of that agent
      Then the publication's checkbox should be ticked
