# language: en
Feature: Docauto reading a scan and filling the template
  A marked-up form is used by two automation blocks: the parse block reads the
  scan attached to a task and extracts the form's fields, the fill block renders
  the marked-up template with those values and attaches the result to the task.

  The cheap first tier does the reading: the Python document worker rasterises
  the scan, levels it and reads it with Tesseract, and only a document it cannot
  read is sent to the paid providers. What the reader returns is the same
  contract every provider returns, which is why the block does not care which
  tier answered.

  Extraction stays in Go. A field carrying a search pattern or a mask is
  resolved from the recognised text without a model; fields without one are
  what the model is asked about.

  @authenticated
  Rule: A published form reads a scan through the document worker

    Background:
      Given the user already has a stored authenticated session
      And a Word form exists whose template is marked up and published
      And the form's fields carry search patterns for the number and the date

    Scenario: An attached scan is recognised and its values extracted
      Given a task with a PDF scan of a purchase order attached
      When the parse block runs with the rules strategy
      Then the extracted contract number should be "4821-07"
      And the extracted contract date should be "12.03.2025"
      And the document should record the scan it was read from

    Scenario: The fill block renders the values into the template
      Given a parsed document on the task
      When the fill block runs for that document
      Then the document should carry an output file
      And the task should hold a filled "document.docx" attachment

  @authenticated
  Rule: The parse block is started by the automation that owns it

    Scenario: A webhook trigger runs the parse block
      Given an active automation whose trigger is pinned to the scan's task
      When the trigger's webhook is called with its token
      Then the run should record the produced document on the task
