<#import "template.ftl" as layout>
<#import "parts.ftl" as parts>
<@layout.registrationLayout displayMessage=!messagesPerField.existsError("username"); section>
<#if section == "before"><a class="back" href="${url.loginUrl}"><i class="i i-arrow-left" aria-hidden="true"></i><span>${msg("backToLogin")}</span></a>
<#elseif section == "header">${msg("emailForgotTitle")}
<#elseif section == "form">
  <form id="kc-reset-password-form" action="${url.loginAction}" method="post" data-once>
    <@parts.field name="username" label=msg("email") value=(auth.attemptedUsername!"") autocomplete="username" inputmode="email" autofocus=true />
    <button class="button primary" type="submit">${msg("sendLink")}</button>
  </form>
</#if>
</@layout.registrationLayout>
