@projects @docauto
Feature: Docauto template Studio
  A docauto form is only useful once its template says where each field goes.
  The Studio page at Settings > Forms > <form> shows the uploaded template -
  a Word/Excel document rendered as a PDF preview with a text layer, or the
  structure of an uploaded JSON template - and lets a member place fields on
  it.  Publishing is refused until every field has a place, and a repeating
  row may only hold the fields of its own group.

  This feature covers both branches: an uploaded JSON structure is the tree in
  the middle pane and a click binds the active field to a path, while an
  uploaded Word file is the outline of its paragraphs and table cells and
  marking a block writes the placeholder into the document.  It also covers the
  automatic pass, which marks only the places the template names outright - a
  label with a value after it, a blank, a table heading - and asks before it
  writes anything.

  @authenticated
  Rule: Marking up a JSON template

    Background:
      Given the user already has a stored authenticated session
      And a JSON form exists whose template holds "contract.number",
      "contract.date", "items[].name" and "items[].price"

    Scenario: The Studio opens with nothing bound
      When the user opens the form's markup page
      Then the "Template markup" heading should be visible
      And the readiness strip should say "Not ready:"
      And the unplaced fields should be listed as "not placed: contract_number, item_name"
      And the "Publish" button should be disabled

    Scenario: Binding a scalar path places the field
      When the user selects the field "Contract number"
      And the user clicks the template path "contract.number"
      Then the unplaced fields should be listed as "not placed: item_name"

    Scenario: Binding an array path makes the field part of a repeat group
      When the user selects the field "Item name"
      And the user clicks the template path "items[].name"
      Then the readiness strip should say "Every field is placed"
      And the form should record "items[].name" as the field's path
      And the form should record "items" as the field's repeat group

    Scenario: Every field placed lets the form be published
      When every field has a path
      And the user clicks "Publish"
      Then the page should confirm that version 1 is published
      And the form's status should read "published"

  @authenticated
  Rule: Marking up a Word template

    Background:
      Given the user already has a stored authenticated session
      And a Word form exists whose template is a purchase order with a
      "Номер" paragraph, a "Дата" paragraph and a two-row table

    Scenario: Placing a field on a paragraph writes its placeholder
      When the user opens the form's markup page
      Then the placed counter should read "0 of 5 placed"
      And the unplaced fields should be listed as "not placed: contract_number, contract_date, item_name, item_qty, item_price"
      When the user selects the paragraph "Номер: 000000"
      And the user selects the field "Contract number"
      And the user clicks "Mark the whole block"
      Then the outline should show "{{contract_number}}"

    Scenario: A repeating table row holds the group's fields
      When the user places "Item name", "Item quantity" and "Item price" on
      the table's data row cells
      And the user marks that row as the repeat group "items"
      Then the outline should mark the row as repeating "items"
      And the readiness strip should say "Every field is placed"
      When the user clicks "Publish"
      Then the page should confirm that version 1 is published
      And the stored template should contain every field's placeholder
      And the stored template should mark the "items" row as repeating

  @authenticated
  Rule: The system marks up what the template names

    Background:
      Given the user already has a stored authenticated session
      And a Word form exists whose fields are labelled with the words the
      template itself prints

    Scenario: One click fills in the unambiguous places
      When the user opens the form's markup page
      And the user clicks "Automatically"
      Then the dialog should report "Found 3 of 4, already marked: 0"
      And the field the template never mentions should be listed as not found
      When the user clicks "Apply (3)"
      Then the placed counter should read "3 of 4 placed"
      And the stored template should hold those three placeholders
      And the stored template should mark the "items" row as repeating

    Scenario: A field already marked keeps its place
      When the user clicks "Automatically" again
      Then the dialog should report "Found 0 of 4, already marked: 3"
      And the "Apply" button should be disabled

  @authenticated
  Rule: The Studio is reachable from where the template is made

    Background:
      Given the user already has a stored authenticated session
      And a Word form exists in the project's document forms

    Scenario: The forms list names the page it opens
      When the user opens the project's document forms settings
      Then the form's row should offer a "Mark up" link
      When the user clicks "Mark up"
      Then the markup page for that form should open

    Scenario: The editor enters the Studio without losing the draft
      When the user opens the form's editor
      Then the placeholder hint should point at the Studio rather than at typing
      And the editor should offer a "Mark up the template" action
      When the user clicks "Mark up the template"
      Then the draft should be stored and the markup page for that form should open

  @authenticated
  Rule: Publishing is gated on the markup

    Background:
      Given the user already has a stored authenticated session
      And a JSON form exists with a field that has no path

    Scenario: The publish button explains why it is off
      When the user opens the form's markup page
      Then the "Publish" button should be disabled
      And its title should say that every field must be placed on the template

    Scenario: The API refuses to publish an unmarked form
      When the user calls the publish endpoint for that form
      Then the response status should be 422
      And the error code should be "DOCAUTO_TEMPLATE_NOT_MARKED"
