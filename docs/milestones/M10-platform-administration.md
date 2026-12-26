# M10: Administration of the platform

| Acceptance criterion | State | Evidence |
|---|---|---|
| Creating a tenant can be repeated | Done at the command line since M2 and M3, on the website in part B | `TestCreateContinuesAfterAFailure`, `TestConnectFiles`, `TestSetupStepByStep`, `make smoke`, `make e2e` |
| Quotas are enforced | Done since M3 (ADR-018), changes on the website in part A; plans and people in part C | `internal/files`, `TestLimits`, `TestPlans`, `TestLimitOfPeople`, `make smoke` |
| What a suspension does is documented and tested | Done | the table below |

## Parts
| Part | Content | State |
|---|---|---|
| A | Operators with their own login, program and website; organizations with state and limits; suspending with a reason; log (ADR-035) | Done |
| B | Creating and renaming organizations on the website, done by a program of its own; page for problems and health (ADR-036) | Done |
| C | Use of storage per day, plans with limits, subscriptions, overview (ADR-037) | Done |

## Criteria for part A
| Criterion | Evidence |
|---|---|
| Only operators get in, and only with password and second factor | `TestOnlyOperatorsGetIn`, `TestOperators`, `make smoke`, `make e2e` |
| Sessions of tenants are worthless there, and those of operators at tenants | `TestOnlyOperatorsGetIn`, `make smoke` |
| Neither program nor website has what belongs to the other | `TestRoutesMatchOpenAPI` of both programs, `make smoke` |
| The program cannot read users, documents or the logs of tenants, even with a wrong query | `TestRoleOfThePlatform` |
| A removed operator is out at once, and comes back only with a new password and second factor | `TestOperators`, `TestOperatorSessionsAreConfirmed`, `make smoke` |
| Only a tenant with the right state is suspended or activated, once, also with two operators at the same moment | `TestSuspension`, `TestSuspendingAtTheSameTime` |
| Whatever operators do is in the log, and the tenant sees its part without names and reasons | `TestSuspension`, `TestLimits`, `make smoke` |
| Every action has words on the page | every database test, `TestRoutesMatchOpenAPI`, `platform.test.ts` |

## Criteria for part B
| Criterion | Evidence |
|---|---|
| Setting up goes on after a failure in every step, after a stop of the program, and leaves nothing double | `TestSetupStepByStep`, `TestSetupStopsInTheMiddle` |
| Several copies of the program do not disturb each other | `TestSeveralProvisioners` |
| What an operator corrects during a step counts, not the old value | `TestSetupNoticesChanges` |
| Nobody can sign in before everything is ready | `TestSetupStepByStep`, `make smoke` |
| The website for operators cannot put anybody into an organization that was open, or give it another storage | `TestSetupDoesNotOpenActiveTenants`, `TestRoleOfThePlatform`, `TestCreate` |
| Wrong, taken and reserved short names are refused | `TestCreate` |
| Every order, stop, correction and new name is in the log, without email addresses | `TestCreate`, `TestRename` |
| A new name reaches the sign-in page | `TestSetupStopsAndIsRenamed`, `make smoke` |
| Every program gives signs of life; one that is silent is shown | `TestRun` in `heartbeat`, `TestHealth`, `make smoke` |
| Problems reach the page as kinds and numbers only | `TestProblems`, `TestNoteProblems`, `make smoke` |

## Criteria for part C
| Criterion | Evidence |
|---|---|
| A change of a plan reaches all who follow it and nobody else; own limits stay | `TestPlans`, `make e2e` |
| Changes of plans, limits and subscriptions at the same moment leave nobody with wrong limits | `TestPlansAtTheSameTime` |
| Nobody can invite or enable more people than allowed, also with many invitations at once; nobody is locked out | `TestLimitOfPeople`, `make smoke`, `make e2e` |
| Limits that are set before the storage exists count when it is connected | `TestLimits` of both packages, `make smoke` |
| The highest values of each day are kept, also if measuring is repeated; nothing is invented | `TestSubscribeAndUsage`, `chart.test.ts` |
| The table for invoices is the same on the website and at the command line, safe to open in a spreadsheet, and its export is in the log | `TestUsage`, `TestSubscribeAndUsage`, `make smoke` |
| The overview shows full storage, taken places and ended subscriptions of active organizations | `TestOverview`, `make e2e` |
| An ended subscription changes nothing by itself | `make smoke` |
| The program for operators can neither change what was measured nor delete a plan; tenants reach none of it | `TestRoleOfThePlatform`, `TestOtherTenantIsOutOfReachInEveryTable` |

## What a suspension does
| What | During the suspension | Evidence |
|---|---|---|
| People of the tenant | signed out at once, cannot sign in; the page says that the address is not in use | `TestSuspension`, `make smoke`, `make e2e` |
| Links and visitors from outside | locked, also a visit that has begun | `TestWhenLinksStop` |
| A download that is running | ends by itself; the next one is refused | |
| Emails and codes | wait | `TestEmailsDuringFailures` |
| Workflows | deadlines and waiting times go on, but nothing happens before the activation | `TestWorkflowsOfOthersAreOutOfReach` |
| Search, texts of files, pictures of pages | wait and catch up | `TestIndexDuringFailures`, `TestReadingDuringFailures` |
| Destruction | waits, because nobody could stop it | `TestDestructionDuringFailures` |
| Files that were uploaded already | are checked and stored, so that they do not get lost | `TestUploadsOfASuspendedTenantAreNotLost` |
| Daily comparison of the files, measuring the use | goes on | |
| Periods of retention rules | go on; nothing is destroyed at their end | ADR-032 |
| Data | nothing is deleted, at no time | |
| After the activation | everybody signs in again; what waited is done | `TestSuspension`, `make smoke` |

## Limits
- Usage is measured about once a minute. What is stored and gone again in between is not seen.
- The use of downloads, search or processing is not measured, only storage, files and people.
- The day of the measurement and the last day of a subscription are days in UTC.
- An organization cannot be deleted, and its short name cannot be changed. An order can only be stopped.
- Whether an operator is told about problems by email: no. Somebody has to look at the page. Alerts come with M11.
- The page "Health" shows what the programs can reach. It does not ask the OpenCloud of every organization; the daily check does.
- Services that were stopped on purpose for good stay on the page as "No sign of life" if no other copy runs.
- Keycloak must be used by the DMS alone: a realm that has the short name of a new organization already would be taken over.
- All operators have the same rights.
- The list has no order by size, and no total number.
- There is no message to a tenant about a suspension. Operators have to write to them.
- The page of the invitation and the login page have the design of Keycloak.
- See also the consequences of ADR-035.
