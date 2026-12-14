@projects @skills
Feature: The workspace skill catalog

  A multi-file skill is one directory: SKILL.md plus the scripts, templates and
  assets it needs. Skills live in a workspace-wide catalog, and an agent
  attaches one by checkbox — the same agent_skills row an inline skill uses,
  with a package_id stamping it as multi-file. The catalog is shared, so the
  same entry serves every agent.

  A catalog row shows the version, where the skill came from and how many
  agents attach it. The eye opens the entry's file tree and SKILL.md before it
  is attached, the refresh button re-imports a Git skill and reports the files
  that appeared, changed or vanished, and the trash can deletes the entry —
  first asking, because every agent that attached it loses the package's files.
  The API refuses such a delete with SKILL_PACKAGE_IN_USE unless the caller
  confirms the detach, which is what the dialog does.

  The scenarios create their own project, agent and catalog entry (names
  prefixed "E2E_SKILL_CATALOG_") and delete them afterwards.

  @authenticated
  Rule: Attaching a catalog skill to an agent

    Background:
      Given the user already has a stored authenticated session
      And a project exists with an LLM agent
      And the workspace catalog holds a two-file skill
      And the user has opened the agent's detail page on the "Skills" tab

    Scenario: The catalog lists the skill with its metadata
      Then the catalog row should show the skill's version and source
      And it should list the skill's files and updated date
      And it should not show a usage count, because no agent attaches it yet
      And a Git-only refresh action should not be offered for an uploaded skill

    Scenario: Checking the catalog checkbox attaches the skill
      When the user checks the skill in the catalog
      Then the skill should appear among the agent's attached skills
      And the agent should receive an enabled skill row
      And the catalog row should say that one agent attaches it

    Scenario: The attach toggle disables the skill without detaching it
      Given the skill is attached to the agent
      When the user switches the attached skill off
      Then a PATCH request should be sent with is_enabled false
      And the catalog checkbox should stay checked

    Scenario: The preview opens the file tree and the manifest
      When the user opens the skill's preview
      Then the dialog should list SKILL.md and the skill's script
      And the manifest text should be displayed

  @authenticated
  Rule: Deleting a catalog skill

    Background:
      Given the user already has a stored authenticated session
      And a project exists with an LLM agent
      And the workspace catalog holds a two-file skill
      And the user has opened the agent's detail page on the "Skills" tab

    Scenario: An attached skill is refused until the detach is confirmed
      Given the skill is attached to the agent
      When the API is asked to delete the skill without detach
      Then the API should answer SKILL_PACKAGE_IN_USE
      When the user deletes the skill from the catalog and confirms
      Then the skill should disappear from the catalog
      And the agent should keep it as an ordinary text skill

    Scenario: An unattached skill deletes after one confirmation
      When the user deletes the skill from the catalog and confirms
      Then the skill should disappear from the catalog
      And the agent should have no skills attached
