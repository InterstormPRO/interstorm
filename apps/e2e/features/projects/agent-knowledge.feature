@projects @knowledge
Feature: Binding knowledge bases to an agent

  An agent reaches the workspace's knowledge bases only through a binding, and
  the binding lives on the agent: a base does not know which agents read it.
  The agent detail page therefore carries a "Knowledge" tab listing every base
  with one checkbox each, and toggling a checkbox replaces the agent's whole
  binding set (PUT .../kb-bindings). That set is the entire authorization story
  for retrieval — whether Interstorm PRO retrieves passages automatically or the agent
  calls its own rag_search tool, an unbound base is out of reach.

  The tab is hidden for ACP agents because Interstorm PRO's own chat loop is the only
  retrieval path: an ACP agent runs its own tooling and never receives
  retrieved passages. Changing the bindings takes agents:write on the agent;
  the "Manage knowledge bases" shortcut to the workspace library only appears
  for viewers who hold the global settings:write permission.

  The scenarios create their own project, agent and bases (names prefixed
  "E2E_AGENT_KB_") and delete them afterwards.

  @authenticated
  Rule: The Knowledge tab of an LLM agent

    Background:
      Given the user already has a stored authenticated session
      And a project exists with an LLM agent
      And the workspace holds a knowledge base
      And the user has opened the agent's detail page

    Scenario: The tab lists the workspace bases
      When the user opens the "Knowledge" tab
      Then the heading "Knowledge and data" should be displayed
      And the knowledge base should be listed with its document count
      And its checkbox should be unchecked
      And the note explaining that an agent searches only bound bases should be displayed

    Scenario: An administrator gets a shortcut to the workspace library
      When the user opens the "Knowledge" tab
      Then a link to the Settings page's knowledge section should be displayed

    Scenario: Checking a base binds it to the agent
      When the user checks the knowledge base
      Then a PUT request should be sent to the agent's kb-bindings endpoint with only that base
      And the knowledge base's checkbox should stay checked

    Scenario: Unchecking the last base clears the agent's bindings
      Given the agent is bound to the knowledge base
      When the user unchecks the knowledge base
      Then a PUT request should be sent to the agent's kb-bindings endpoint with no bases
      And the knowledge base's checkbox should be unchecked

  @authenticated
  Rule: ACP agents have no knowledge tab

    Background:
      Given the user already has a stored authenticated session
      And a project exists with an ACP agent

    Scenario: The Knowledge tab is hidden for an ACP agent
      When the user opens the ACP agent's detail page
      Then no "Knowledge" tab should be displayed
