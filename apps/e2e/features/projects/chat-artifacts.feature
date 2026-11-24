@projects @agents @conversations @artifacts
Feature: Artifacts in a chat reply
  A reply can carry more than prose. In quick mode (no sandbox) the agent
  writes a ```mermaid fence and the thread draws the diagram, or writes a
  ```html fence and the thread shows the page in an isolated iframe behind a
  "Preview" button. In plan mode the agent first lays out a numbered plan,
  works through it, and the files it produced appear under the reply as
  conversation attachments - a card with the name, kind and size, a preview
  by type and a direct download link.

  The transcript never trusts the markup: a fence's page and an uploaded .html
  file both run in an iframe with sandbox="allow-scripts" and nothing else, so
  it has an opaque origin, cannot read the app's cookies or storage, and
  cannot navigate the page away. Unit tests pin that attribute
  (apps/web/src/components/chat/artifacts.test.tsx).

  The e2e stack has no real sandbox and no LLM, so these scenarios play the
  ACP daemon's part with a fake bridge (as acp-agent-conversations.feature
  does): the reply text, its tool calls and the attachment event are streamed
  the way the real runner emits them, while the attachment itself is uploaded
  through the agent API and served by the API's own content endpoint.

  Background:
    Given the user already has a stored authenticated session
    And a project named "E2E_ART" exists
    And the project has an ACP agent with a generated bridge token
    And a fake bridge is connected for that agent

  Rule: Quick mode - diagrams and pages

    Scenario: A mermaid fence in the reply is drawn as a diagram
      When the agent replies with a mermaid fence
      And the user opens that conversation
      Then the reply should show the diagram rendered, not its source
      And the diagram should be drawn on both desktop and mobile layouts

    Scenario: An HTML fence in the reply is previewed in a sandboxed iframe
      When the agent replies with an HTML page fence
      And the user opens that conversation
      Then the reply should show the page in an iframe with sandbox "allow-scripts"
      When the user presses "Preview"
      Then the page should open in an equally sandboxed frame

  Rule: Plan mode - files under the reply

    Scenario: The composer offers "Request a plan"
      When the user opens a conversation with the agent
      And the user presses "Request a plan"
      Then the composer should hold the plan-mode directive

    Scenario: A planned turn leaves its files as attachments
      When the agent replies with a numbered plan and produces files
      And the user opens that conversation
      Then the reply should show the numbered plan
      And the attachments should be listed as cards with their names and kinds
      When the user opens the image's preview
      Then the image should be shown in the preview surface
      And each file should offer a direct download link

  # The single-file card on a phone slides up as a sheet that is dismissed by
  # swiping it down (useIsMobile + the drawer); these scenarios assert the same
  # preview body through whichever surface the viewport gets.
