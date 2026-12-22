# Design Standard

How to write high level design docs.

## Formats

### Objectives

Objective docs live in `design/objectives/`. They outline at a high level what the repo should do

* Write the doc as an itemized outline
* Group similar items by section
* Link experience docs in the first item that mentions them
* Describe what should be excluded only if that is the simplest approach

### Experience

Experience docs live in `design/experience/`. They outline at a high level how the repo meets its objectives through user experience, such as a CLI tool, website, app interaction flow, or API design.

## Organization

* Separate objective and experience docs by scope. Each doc covers one scope
* Keep scope narrow. Major design elements should have their own files
* Include a `README.md` in `design/` that indexes all objective and experience docs
* Follow milestones. Everything mentioned in next milestone should have a complete design

## Writing

* Use consistent language. A single concept should use the same nouns and verbs
