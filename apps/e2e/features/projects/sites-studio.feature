@projects @sites-studio
Feature: Site studio
  A site is an Astro workspace inside its own environment. The studio
  (routes/_authenticated/projects/$projectId/sites/$siteId.tsx and its index
  route) is the owner's one screen for it: the live dev-server preview, the
  page strip, and the agent chat beside them. The header reports what the live
  address serves and how that relates to the workspace ("Publishing",
  "Published", "Unpublished changes", "Never published"), and offers the one
  action that makes them match again.

  Editing happens on the page itself. The kit marks every editable node with
  data-paca-field, the injected runtime reports the marker the owner clicked,
  and the studio opens a small editor over it; saving writes the collection
  entry, commits the workspace and — when auto-publish is on — queues a publish
  pass. Clicking a rendered form opens its own panel instead, because a form's
  fields are site rows rather than page content.

  Every publish is one row of the deploy ledger, and the workspace's own git
  history is what makes a row returnable: the header's "Version history" sheet
  lists the ledger and rolls the site back to any commit that shipped.

  Sites are provisioned by a background worker, so a project whose stack cannot
  launch a container never reaches "Ready". The scenarios below then skip rather
  than fail: they assert what a ready site does, not that provisioning works.

  Every project is born with its sites module switched off, and the whole studio
  answers 403 until a super admin switches it on — so the spec turns it on right
  after creating its project. The gate itself is a route guard covered by the Go
  tests; nothing here depends on it being refused.

  @authenticated
  Rule: The studio opens on a ready site

    Scenario: The studio shows the preview, the page strip and the assistant
      Given a project named "E2E_SITE_STUDIO"
      And a site "e2e-site-<run>" in the "Ready" status inside "E2E_SITE_STUDIO"
      When the user opens the site's studio
      Then the preview frame should show the site's own pages
      And the page strip should list the workspace's routes with a "New page" action
      And the "Assistant" panel should be visible

    Scenario: A new page lands in the strip and answers in the preview
      Given a ready site with a page strip
      When the user creates a page at route "e2e-page"
      Then the strip should list "/e2e-page"
      And the workspace's pages list should contain the route

  @authenticated
  Rule: Inline editing writes the site and republishes it

    Scenario: A clicked field is edited in place and published
      Given a ready site whose preview renders editable markers
      When the user clicks a marker in the preview and saves a new value
      Then the editor should close and the preview should show the new value
      And the publish queue should ship a successful deploy for the change
      And the site's public address should serve the new value

    Scenario: Version history rolls the site back to an earlier publish
      Given a ready site with at least two successful deploys
      When the user opens "Version history" and rolls back to an earlier version
      Then a new deploy with the "rollback" source should succeed
      And the site's live address should serve that commit again
      And the workspace should keep the commits made after it

    Scenario: The assistant pane starts a conversation about this site
      Given a ready site in a project with one agent
      When the user types an instruction into the assistant and sends it
      Then the conversation should open inside the studio rather than elsewhere
      And the conversation should belong to the site's own environment
