# M10: Administration of the platform

| Acceptance criterion | State | Evidence |
|---|---|---|
| Creating a tenant can be repeated | Done at the command line since M2 and M3; on the website in part B | `TestCreateContinuesAfterAFailure`, `TestConnectFiles` |
| Quotas are enforced | Done since M3 (ADR-018), changes on the website in part A; plans in part C | `internal/files`, `TestLimits` |
| What a suspension does is documented and tested | Done | the table below |

## Parts
| Part | Content | State |
|---|---|---|
| A | Operators with their own login, program and website; organizations with state and limits; suspending with a reason; log (ADR-035) | Done |
| B | Creating and renaming organizations on the website, done by a worker of its own; page for problems and health | Next |
| C | Use of storage per day, plans with limits, subscriptions, overview | |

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
| Daily comparison of the files | goes on | |
| Periods of retention rules | go on; nothing is destroyed at their end | ADR-032 |
| Data | nothing is deleted, at no time | |
| After the activation | everybody signs in again; what waited is done | `TestSuspension`, `make smoke` |

## Limits of part A
- Organizations are created and connected with `tenantctl` until part B.
- All operators have the same rights.
- The list has no order by size, and no total number.
- There is no message to a tenant about a suspension. Operators have to write to them.
- The page of the invitation and the login page have the design of Keycloak.
- See also the consequences of ADR-035.
