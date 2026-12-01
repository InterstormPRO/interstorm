@projects @agents @conversations @attachments
Feature: A person's own files in a chat dialog
  A dialog is not only what the agent produces. A person can attach a file from
  their own disk - with the paperclip, by dropping it on the composer, or by
  pasting a screenshot - and that file then has to do four jobs: sit under their
  own message as a card they can open and download, reach the agent answering the
  turn, obey the workspace's rules about which files are allowed at all, and stay
  removable only by the person who brought it.

  The bytes never travel in the message. The turn names attachment ids, and the
  runner fetches what those ids mean through the agent's own content endpoint -
  the same endpoint the download link uses - so a ten-megabyte upload never
  becomes a queue message. In quick mode the file's extracted text is placed in
  front of the model directly; in a sandbox it also lands in the working
  directory under .attachments/.

  Files above the size a form can carry go straight from the browser to the
  object store in resumable parts and are still readable end to end - the API
  streams them instead of buffering them. Such a file is too big to have its text
  extracted, and says so on its card rather than looking broken.

  The e2e stack has no sandbox image, so the escalated container never starts
  (as chat-journey.feature notes). Where a sandbox is involved, these scenarios
  stop at what the backend records before it tries, and the file's arrival in
  front of the model is proven by the mock LLM echoing a marker that only the
  attached file carries.

  Background:
    Given the user already has a stored authenticated session
    And a project named "E2E_UPATT" exists
    And the project has a chat agent answered by the mock LLM

  Rule: The file goes in and comes back out

    Scenario: A picked file stages, sends and downloads
      When the user attaches "release-notes.md" in the composer
      Then the tray should name the file and warn that the dialog is shared
      When the user sends a message
      Then their own bubble should hold the file as an attached card
      And the card's download link should return the same bytes
      And the card should still be there after a reload

    Scenario: The attached file is visible to the agent
      When the user uploads a file and names it in a follow-up message
      Then the turn should record the attachment id
      And the reply should echo a marker that only the file carries

    Scenario: The dialog's file is readable through the agent's own route
      When the conversation's agent asks for the attachment's bytes
      Then the API should return them unchanged
      And a different agent should be refused

  Rule: The workspace decides what may come in

    Scenario: A blocked extension never leaves the browser
      When the user attaches a file with a blocked extension
      Then the composer should refuse it and say it is not allowed
      And an API upload of the same file should be refused with 415

    Scenario: A big file goes direct and stays readable
      When the user uploads a file past the form ceiling
      Then the form path should refuse it with 413
      When the same file is sent in presigned parts
      Then it should be recorded as too large to extract text from
      And its full length should still download

    Scenario: Only the author may remove a file
      When another member of the project deletes the attachment
      Then the API should refuse them as not the author
      When the person who uploaded it deletes it
      Then the file should be gone from the dialog

  Rule: The file belongs to the dialog, not to the mode

    Scenario: An escalated turn keeps its attachment
      When the user turns on the sandbox and sends a file in the same message
      Then the conversation should escalate to the sandbox twin
      And the dialog should still list the file under their message

  # Attachment limits themselves are edited by a superadmin in the admin security
  # section; the card's rendering is covered by apps/web's unit tests, and the
  # staged-attachment store's branches (paste, retry, refusal) by its own spec.
