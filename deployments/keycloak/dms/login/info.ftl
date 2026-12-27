<#-- As in Keycloak, with a button instead of a small link, and with its own words for an invitation. -->
<#import "template.ftl" as layout>
<#import "buttons.ftl" as buttons>
<@layout.registrationLayout displayMessage=false; section>
    <#if section = "header">
        <#if requiredActions??>${msg("dmsInvitationTitle")}<#elseif messageHeader??>${kcSanitize(msg("${messageHeader}"))?no_esc}<#else>${msg("dmsInfoTitle")}</#if>
    <#elseif section = "form">
    <div id="kc-info-message">
        <#if requiredActions??>
            <p>${msg("dmsInvitationText")}</p>
            <ol class="pf-v5-c-list">
                <#-- In the order in which Keycloak asks. The link itself has shown that the address is right. -->
                <#assign order = ["UPDATE_PROFILE", "CONFIGURE_TOTP", "UPDATE_PASSWORD"]>
                <#list order as action><#if requiredActions?seq_contains(action)><li>${msg("requiredAction.${action}")}</li></#if></#list>
                <#list requiredActions as action><#if !order?seq_contains(action) && action != "VERIFY_EMAIL"><li>${msg("requiredAction.${action}")}</li></#if></#list>
            </ol>
        <#else>
            <p>${message.summary}</p>
        </#if>
        <#if !skipLink??>
            <#if pageRedirectUri?has_content>
                <@buttons.buttonLink href=pageRedirectUri label="backToApplication" class=["kcButtonPrimaryClass", "kcButtonBlockClass"]/>
            <#elseif actionUri?has_content>
                <@buttons.buttonLink href=actionUri label="proceedWithAction" class=["kcButtonPrimaryClass", "kcButtonBlockClass"]/>
            <#elseif (client.baseUrl)?has_content>
                <@buttons.buttonLink href=client.baseUrl label="backToApplication" class=["kcButtonPrimaryClass", "kcButtonBlockClass"]/>
            </#if>
        </#if>
    </div>
    </#if>
</@layout.registrationLayout>
