@projects @agents @conversations @dialogs
Feature: Chat dialogs
  A dialog is a chat with an agent that belongs to the page rather than to a
  task run: it is started from the Conversations page's composer, is titled
  after its first message, and keeps its whole history so it can be answered,
  renamed and deleted like any other conversation. A dialog carries
  source_channel "chat" and has no chat session of its own — the agent
  answers it over the fast chat loop.

  The Conversations page has two tab-separated lists that share one layout
  (ConversationsLayout, see conversations.feature): "Dialogs" — the default,
  listed by GET /projects/{projectId}/chat/dialogs or GET /agents/chat/dialogs
  — and "Runs", the pre-dialog history of chat sessions and triggered
  conversations (the legacy lists, which exclude source_channel "chat"). The
  two lists are disjoint, so neither ever shows the other's conversations.

  A project dialog is shared with the whole project; a workspace dialog
  (started outside a project, from the global Conversations page) is private
  to the account that created it, mirroring global chat sessions.

  The e2e stack has no valid LLM credentials, so a seeded dialog's turn ends
  "Failed" within seconds. These scenarios do not depend on a live reply.

  @authenticated
  Rule: Project dialogs

    Background:
      Given the user already has a stored authenticated session
      And a project named "E2E_DLG_LIST_PROJECT" exists
      And "E2E_DLG_LIST_PROJECT" has two agents named "E2E_DLG_AGENT" and "E2E_DLG_OTHER_AGENT"

    Scenario: The Conversations page opens on the Dialogs tab
      When the user navigates to the Conversations page for "E2E_DLG_LIST_PROJECT"
      Then the "Dialogs" tab should be selected
      And the "Runs" tab should be offered next to it
      And the conversations list should display the "No dialogs yet" empty state

    Scenario: Switching to Runs shows the pre-dialog history and its own empty state
      Given "E2E_DLG_LIST_PROJECT" has no runs
      When the user navigates to the Conversations page for "E2E_DLG_LIST_PROJECT"
      And the user selects the "Runs" tab
      Then the "Runs" tab should be selected
      And the conversations list should display the "No conversations yet" empty state

    Scenario: Sending a message from the Dialogs tab starts a dialog and opens it
      When the user navigates to the Conversations page for "E2E_DLG_LIST_PROJECT"
      And the user selects "E2E_DLG_AGENT" in the inline agent picker
      And the user types "E2E_DLG_FIRST_MESSAGE" into the composer
      And the user sends the message
      Then the page URL should be the project conversation detail URL for the new conversation
      And the conversation timeline should display the message "E2E_DLG_FIRST_MESSAGE"
      And the new conversation should be listed by the project's dialogs API
      And the new conversation should not be listed by the project's conversations API

    Scenario: A dialog is titled after its first message
      Given "E2E_DLG_LIST_PROJECT" has a dialog started with "E2E_DLG_TITLE_MESSAGE"
      When the user navigates to the Conversations page for "E2E_DLG_LIST_PROJECT"
      Then the conversations list should show an item titled "E2E_DLG_TITLE_MESSAGE"
      And no item should be labelled with the agent's name "E2E_DLG_AGENT"

    Scenario: Opening a dialog shows the chat session header and a reply composer
      Given "E2E_DLG_LIST_PROJECT" has a dialog started with "E2E_DLG_OPEN_MESSAGE"
      When the user opens that dialog
      Then the conversation header should display "Chat session"
      And the conversation timeline should display the message "E2E_DLG_OPEN_MESSAGE"
      And a message composer should be offered to reply

    Scenario: Dialogs and runs are kept in separate lists
      Given "E2E_DLG_LIST_PROJECT" has a dialog started with "E2E_DLG_ONLY_DIALOG"
      And "E2E_DLG_LIST_PROJECT" has a chat conversation with "E2E_DLG_AGENT"
      When the user navigates to the Conversations page for "E2E_DLG_LIST_PROJECT"
      Then the conversations list should show an item titled "E2E_DLG_ONLY_DIALOG"
      And the conversations list should not show an item for "E2E_DLG_AGENT"
      When the user selects the "Runs" tab
      Then the conversations list should show an item for "E2E_DLG_AGENT"
      And the conversations list should not show an item titled "E2E_DLG_ONLY_DIALOG"

    Scenario: A dialog can be renamed from the Dialogs tab
      Given "E2E_DLG_LIST_PROJECT" has a dialog started with "E2E_DLG_RENAME_BEFORE"
      And the user has navigated to the Conversations page for "E2E_DLG_LIST_PROJECT"
      When the user opens the "More actions" menu on the conversation and selects "Rename"
      And the user enters the title "E2E_DLG_RENAME_AFTER" and confirms with "Rename"
      Then the conversations list should show an item titled "E2E_DLG_RENAME_AFTER"

  @authenticated
  Rule: Workspace dialogs

    A workspace dialog lives outside any project, so it is private to the
    account that started it — the same rule that makes a global chat session
    private to its owner.

    Background:
      Given the user already has a stored authenticated session
      And a global agent named "E2E_DLG_GLOBAL_AGENT" exists

    Scenario: Sending a message from the global Conversations page starts a workspace dialog
      Given a second global agent named "E2E_DLG_GLOBAL_OTHER" exists
      When the user navigates to the global Conversations page
      And the user selects "E2E_DLG_GLOBAL_AGENT" in the inline agent picker
      And the user types "What's on my plate today?" into the composer
      And the user sends the message
      Then the page URL should be the global conversation detail URL for the new conversation
      And the new conversation should be listed by the workspace dialogs API
      And the new conversation should not be listed by the workspace conversations API

    Scenario: A workspace dialog is private to its creator
      Given the caller has a workspace dialog started with "E2E_DLG_PRIVATE_MESSAGE"
      When another signed-in user navigates to the global Conversations page
      Then the conversations list should display the "No dialogs yet" empty state
