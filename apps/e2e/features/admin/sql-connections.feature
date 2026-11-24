@admin @sql
Feature: Workspace database connections

  The data-connector section of the Settings page (Admin > Settings > Databases,
  route /admin/settings?section=connections) holds the workspace's read-only
  SQL connections. A connection is an engine (PostgreSQL, MySQL or SQL Server),
  a host, a port, a database and a login; agents are bound to connections on
  their own Knowledge tab, not here. Writes take the global "settings:write"
  permission, so the section sits next to Branding, Embeddings and Knowledge
  bases under "Workspace".

  Read-only is not a switch: the agent tools refuse anything but SELECT, SHOW
  and EXPLAIN, so the form shows the checkbox ticked and disabled rather than
  offering a setting that could never be turned off. The account the connection
  signs in with should be read-only as well — that is the stronger guarantee,
  and the form says so.

  The password is never returned by the API. On an edit an empty password field
  keeps the stored one, and only a typed value replaces it. An empty port takes
  the engine's default (5432, 3306 or 1433). "Test" opens a real socket and
  reports the latency and the server version, or the database's own error
  message instead of a generic failure.

  A connection cannot be seen by an agent that is not bound to it, even when
  the agent knows its name: the binding on the agent is the whole authorization
  story, exactly as it is for a knowledge base.

  The scenarios below clean up the connections and projects they create
  (names prefixed "E2E_SQL_") and stub the test endpoint, so no scenario
  depends on a reachable database being configured.

  @authenticated
  Rule: The connections section lives in Workspace Settings

    Background:
      Given the user already has a stored authenticated session

    Scenario: The databases section is reachable from the Settings sidebar
      When the user opens the "Databases" section of the Settings page
      Then the "Database connections" heading should be displayed
      And the "New connection" button should be displayed

    Scenario: A workspace with no connections shows an empty state
      Given the workspace has no connections
      When the user opens the "Databases" section of the Settings page
      Then the empty state "No connections yet" should be displayed

  @authenticated
  Rule: Creating a connection

    Background:
      Given the user already has a stored authenticated session
      And the workspace has no connection whose name starts with "E2E_SQL_"
      And the user has opened the "Databases" section of the Settings page

    Scenario: The form has to be filled in before the connection can be created
      When the user clicks "New connection"
      Then the "New connection" dialog should be displayed
      And the create button should be disabled
      When the user fills in the name, host, database and user
      Then the create button should be enabled

    Scenario: A port out of range is refused with an explanation
      When the user clicks "New connection"
      And the user fills in the form with the port "70000"
      Then "The port must be between 1 and 65535." should be displayed
      And the create button should be disabled

    Scenario: Read-only is shown ticked and cannot be switched off
      When the user clicks "New connection"
      Then the "Read-only" checkbox should be checked
      And the "Read-only" checkbox should be disabled

    Scenario: Saving the form stores the connection and lists it
      When the user fills in the form as a MySQL connection and saves it
      Then the connection should appear in the list with its engine and a
        "Read-only" badge
      And the stored connection should have the MySQL default port

    Scenario: A name already taken is reported in the dialog
      Given a connection named "E2E_SQL_DUP" already exists
      When the user fills in the form with that name and saves it
      Then "Another connection already uses this name." should be displayed

  @authenticated
  Rule: Testing and deleting a connection

    Background:
      Given the user already has a stored authenticated session
      And a connection whose name starts with "E2E_SQL_" exists
      And the user has opened the "Databases" section of the Settings page

    Scenario: A successful test shows the latency and the server version
      When the user clicks "Test"
      Then "Connected in 42 ms · PostgreSQL 16.3" should be displayed

    Scenario: A refused test shows the database's own message
      When the database refuses the connection
      And the user clicks "Test"
      Then "Connection failed: connection refused" should be displayed

    Scenario: Deleting a connection removes it from the list
      When the user deletes the connection and confirms
      Then the connection should no longer be listed
      And the API should no longer return it

  @authenticated
  Rule: An agent is bound to a connection on its Knowledge tab

    Background:
      Given the user already has a stored authenticated session
      And a project agent and a workspace connection exist
      And the user has opened the agent's "Knowledge" tab

    Scenario: The Databases block sits under the knowledge bases
      Then the "Databases" block should be displayed
      And the "Manage connections" link should point at the databases section

    Scenario: Checking a connection binds it to the agent
      When the user ticks the connection
      Then the agent's bindings should hold that connection

    Scenario: An agent bound through the API shows the connection ticked
      Given the connection is bound to the agent through the API
      When the user opens the agent's "Knowledge" tab
      Then the connection's checkbox should be checked
