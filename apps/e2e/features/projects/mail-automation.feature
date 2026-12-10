# language: en
Feature: Mail blocks in the automation builder
  A letter that arrives in a project's mailbox can start a graph, answer itself and
  wait for the customer to reply. Three blocks do that, and like every other block
  they are offered by the palette, configured in the node panel and governed by the
  superadmin's block registry.

  Nothing here needs a live mail server. What the builder owes the person drawing
  the graph is that a block exists only where it can fire, that a saved node holds
  what was typed into it, and that a block the administrator switched off cannot be
  drawn at all. That mail is then *read* and *sent* is the engine's business and is
  covered by the worker's tests, not by a browser.

  @authenticated
  Rule: A mail block is offered where it can fire

    Background:
      Given the user already has a stored authenticated session
      And a project exists with a connected team mailbox
      And an automation exists in that project

    Scenario: The letter blocks sit in a mail group of their own
      When the automation builder is opened
      Then the trigger palette should offer "New letter arrives" under "Mail"
      And the action palette should offer "Send a letter" under "Mail"
      And the action palette should offer "Wait for a reply" under "Mail"

    Scenario: A project nobody can read mail for has no trigger to offer
      Given a second project with no mailbox connected
      When the automation builder is opened for that project
      Then the trigger palette should not offer "New letter arrives"

  @authenticated
  Rule: What the panel holds is what the node stores

    Background:
      Given the user already has a stored authenticated session
      And a project exists with a connected team mailbox
      And an automation exists in that project

    Scenario: The trigger remembers the one mailbox it should answer
      When "New letter arrives" is added and narrowed to that mailbox
      Then the saved node's trigger should name that mailbox

    Scenario: The letter block stores the body it was given
      When "Send a letter" is added with a subject and a text body
      Then the saved node's mail config should hold the subject and the body

    Scenario: A letter still being written stays a draft
      When "Send a letter" is added and no body is typed
      Then the panel should say the letter needs a body
      And the node should still save
      But activating a graph holding it should be refused

    Scenario: A pause without a deadline cannot be saved
      When "Wait for a reply" is added and its minutes are left empty
      Then the node should refuse to save
      When the minutes are set to 60
      Then the saved node's mail config should hold wait_minutes 60

  @authenticated
  Rule: The superadmin's block registry governs the mail blocks

    Scenario: A switched-off block leaves the palette and is refused on save
      Given the user already has a stored authenticated session
      And a project exists with a connected team mailbox
      And an automation exists in that project
      And the "Send a letter" block is switched off in the block registry
      When the automation builder is opened
      Then the action palette should not offer "Send a letter"
      And adding a "Send a letter" node through the API should be refused
      And switching the block back on should offer it again
